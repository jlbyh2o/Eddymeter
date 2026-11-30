package wizard

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Host requirements, in bytes.
const (
	// MinMemory is the least RAM Flowalyzer and its databases need.
	MinMemory = 4 << 30
	// RecommendedMemory is the RAM recommended for comfortable use.
	RecommendedMemory = 8 << 30
	// MinFreeDisk is the free space below which the disk check fails.
	MinFreeDisk = 1 << 30
	// RecommendedFreeDisk is the free space below which the disk check
	// warns. Flow data needs room to grow; how much depends on traffic and
	// retention.
	RecommendedFreeDisk = 10 << 30
)

// memoryAllowance is the share of a memory requirement that counts as
// meeting it. The kernel reserves some RAM before /proc/meminfo reports
// MemTotal, so a host with 8 GB installed shows about 7.7 GiB.
const memoryAllowance = 0.9

// meetsMemory reports whether total, as reported by MemTotal, meets a
// requirement of want bytes of installed RAM.
func meetsMemory(total, want uint64) bool {
	return float64(total) >= float64(want)*memoryAllowance
}

// Check states.
const (
	CheckOK      = "ok"
	CheckWarning = "warning"
	CheckFailed  = "failed"
	// CheckUnknown means the value could not be read, for example on an
	// operating system other than Linux.
	CheckUnknown = "unknown"
)

// databaseCheckTimeout bounds each database check.
const databaseCheckTimeout = 3 * time.Second

// DatabaseCheck is the result of checking a database.
type DatabaseCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Version string `json:"version,omitempty"`
	// Message explains a failure.
	Message string `json:"message,omitempty"`
}

// MemoryCheck reports the host's RAM.
type MemoryCheck struct {
	Status string `json:"status"`
	// TotalBytes and AvailableBytes are 0 when unknown.
	TotalBytes       uint64 `json:"total_bytes"`
	AvailableBytes   uint64 `json:"available_bytes"`
	MinBytes         uint64 `json:"min_bytes"`
	RecommendedBytes uint64 `json:"recommended_bytes"`
	Message          string `json:"message,omitempty"`
}

// DiskCheck reports the space on the file system holding the data
// directory.
type DiskCheck struct {
	Status string `json:"status"`
	Path   string `json:"path"`
	// TotalBytes and FreeBytes are 0 when unknown. FreeBytes is the space
	// available to Flowalyzer, which excludes blocks reserved for root.
	TotalBytes           uint64 `json:"total_bytes"`
	FreeBytes            uint64 `json:"free_bytes"`
	MinFreeBytes         uint64 `json:"min_free_bytes"`
	RecommendedFreeBytes uint64 `json:"recommended_free_bytes"`
	Message              string `json:"message,omitempty"`
}

// SystemCheck is the wizard's system check result.
type SystemCheck struct {
	// Status is the worst status of the checks below, ignoring unknown.
	Status    string          `json:"status"`
	Databases []DatabaseCheck `json:"databases"`
	Memory    MemoryCheck     `json:"memory"`
	Disk      DiskCheck       `json:"disk"`
}

// VersionFunc returns a database's server version.
type VersionFunc func(ctx context.Context) (string, error)

// DiskStats is file system usage, as reported by statfs.
type DiskStats struct {
	TotalBytes uint64
	FreeBytes  uint64
}

// SystemChecker runs the system check.
type SystemChecker struct {
	// PostgresVersion and ClickHouseVersion query the databases.
	PostgresVersion   VersionFunc
	ClickHouseVersion VersionFunc
	// MemInfoPath is the meminfo file; it defaults to /proc/meminfo.
	MemInfoPath string
	// DataDir is the directory whose file system is checked.
	DataDir string
	// StatFS reads file system usage; it defaults to the operating
	// system's statfs.
	StatFS func(path string) (DiskStats, error)
}

// Run checks the databases, memory, and disk. Problems are reported in the
// result, not as errors.
func (c *SystemChecker) Run(ctx context.Context) SystemCheck {
	res := SystemCheck{Databases: make([]DatabaseCheck, 2)}
	var wg sync.WaitGroup
	for i, db := range []struct {
		name    string
		version VersionFunc
	}{{"PostgreSQL", c.PostgresVersion}, {"ClickHouse", c.ClickHouseVersion}} {
		wg.Go(func() { res.Databases[i] = checkDatabase(ctx, db.name, db.version) })
	}
	res.Memory = c.checkMemory()
	res.Disk = c.checkDisk()
	wg.Wait()

	res.Status = CheckOK
	statuses := []string{res.Memory.Status, res.Disk.Status}
	for _, db := range res.Databases {
		statuses = append(statuses, db.Status)
	}
	for _, s := range statuses {
		switch {
		case s == CheckFailed:
			res.Status = CheckFailed
		case s == CheckWarning && res.Status == CheckOK:
			res.Status = CheckWarning
		}
	}
	return res
}

func checkDatabase(ctx context.Context, name string, version VersionFunc) DatabaseCheck {
	out := DatabaseCheck{Name: name}
	if version == nil {
		out.Status = CheckUnknown
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, databaseCheckTimeout)
	defer cancel()
	v, err := version(ctx)
	if err != nil {
		out.Status = CheckFailed
		out.Message = fmt.Sprintf("%s is not reachable. Flowalyzer needs it to store data; check that it is running.", name)
		return out
	}
	out.Status = CheckOK
	out.Version = strings.TrimSpace(v)
	return out
}

func (c *SystemChecker) checkMemory() MemoryCheck {
	out := MemoryCheck{MinBytes: MinMemory, RecommendedBytes: RecommendedMemory}
	path := c.MemInfoPath
	if path == "" {
		path = "/proc/meminfo"
	}
	f, err := os.Open(path) //nolint:gosec // The path is configuration, not user input.
	if err != nil {
		out.Status = CheckUnknown
		out.Message = "The amount of memory could not be read."
		return out
	}
	defer func() { _ = f.Close() }()
	info, err := ParseMemInfo(f)
	if err != nil {
		out.Status = CheckUnknown
		out.Message = "The amount of memory could not be read."
		return out
	}
	out.TotalBytes, out.AvailableBytes = info.TotalBytes, info.AvailableBytes
	out.Status, out.Message = memoryStatus(info.TotalBytes)
	return out
}

func memoryStatus(total uint64) (string, string) {
	switch {
	case !meetsMemory(total, MinMemory):
		return CheckFailed, fmt.Sprintf("This server has %s of memory, less than the %s minimum. The databases may run out of memory.",
			FormatBytes(total), FormatBytes(MinMemory))
	case !meetsMemory(total, RecommendedMemory):
		return CheckWarning, fmt.Sprintf("This server has %s of memory. It meets the %s minimum, but %s is recommended.",
			FormatBytes(total), FormatBytes(MinMemory), FormatBytes(RecommendedMemory))
	}
	return CheckOK, ""
}

func (c *SystemChecker) checkDisk() DiskCheck {
	out := DiskCheck{Path: c.DataDir, MinFreeBytes: MinFreeDisk, RecommendedFreeBytes: RecommendedFreeDisk}
	if c.DataDir == "" {
		out.Status = CheckUnknown
		out.Message = "The free disk space could not be read."
		return out
	}
	statfs := c.StatFS
	if statfs == nil {
		statfs = osStatFS
	}
	// The data directory may not exist yet; check the file system it will
	// be created on.
	path := c.DataDir
	stats, err := statfs(path)
	for errors.Is(err, fs.ErrNotExist) && filepath.Dir(path) != path {
		path = filepath.Dir(path)
		stats, err = statfs(path)
	}
	if err != nil {
		out.Status = CheckUnknown
		out.Message = "The free disk space could not be read."
		return out
	}
	out.TotalBytes, out.FreeBytes = stats.TotalBytes, stats.FreeBytes
	switch {
	case stats.FreeBytes < MinFreeDisk:
		out.Status = CheckFailed
		out.Message = fmt.Sprintf("Only %s is free. Flowalyzer needs room to store flows; free some space first.",
			FormatBytes(stats.FreeBytes))
	case stats.FreeBytes < RecommendedFreeDisk:
		out.Status = CheckWarning
		out.Message = fmt.Sprintf("%s is free. Flow data grows with traffic and retention; at least %s is recommended.",
			FormatBytes(stats.FreeBytes), FormatBytes(RecommendedFreeDisk))
	default:
		out.Status = CheckOK
	}
	return out
}

// MemInfo is the memory reported by /proc/meminfo.
type MemInfo struct {
	TotalBytes     uint64
	AvailableBytes uint64
}

// ParseMemInfo reads MemTotal and MemAvailable from the contents of
// /proc/meminfo. MemAvailable is missing on very old kernels; it is then
// estimated as MemFree plus Buffers and Cached.
func ParseMemInfo(r io.Reader) (MemInfo, error) {
	values := map[string]uint64{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		key, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		n, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		if len(fields) > 1 && fields[1] == "kB" {
			n *= 1024
		}
		values[key] = n
	}
	if err := sc.Err(); err != nil {
		return MemInfo{}, err
	}
	total, ok := values["MemTotal"]
	if !ok || total == 0 {
		return MemInfo{}, errors.New("meminfo has no MemTotal")
	}
	avail, ok := values["MemAvailable"]
	if !ok {
		avail = values["MemFree"] + values["Buffers"] + values["Cached"]
	}
	return MemInfo{TotalBytes: total, AvailableBytes: avail}, nil
}

// FormatBytes formats a size in binary units, such as "3.8 GiB".
func FormatBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatUint(n, 10) + " B"
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	v := float64(n) / float64(div)
	prec := 1
	if v >= 100 || v == float64(int64(v)) {
		prec = 0
	}
	return strconv.FormatFloat(v, 'f', prec, 64) + " " + string("KMGTP"[exp]) + "iB"
}
