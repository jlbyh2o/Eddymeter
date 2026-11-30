package wizard

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const gib = 1 << 30

// memInfo returns /proc/meminfo contents with the given sizes in kB.
func memInfo(totalKB, availKB string) string {
	return "MemTotal:       " + totalKB + " kB\n" +
		"MemFree:         1000000 kB\n" +
		"MemAvailable:   " + availKB + " kB\n" +
		"Buffers:          200000 kB\n" +
		"Cached:          3000000 kB\n" +
		"HugePages_Total:       0\n"
}

func writeFile(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "meminfo")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseMemInfo(t *testing.T) {
	info, err := ParseMemInfo(strings.NewReader(memInfo("16314484", "9876543")))
	if err != nil {
		t.Fatal(err)
	}
	if info.TotalBytes != 16314484*1024 || info.AvailableBytes != 9876543*1024 {
		t.Errorf("info = %+v", info)
	}

	// Old kernels have no MemAvailable.
	info, err = ParseMemInfo(strings.NewReader("MemTotal: 4000 kB\nMemFree: 100 kB\nBuffers: 20 kB\nCached: 300 kB\n"))
	if err != nil {
		t.Fatal(err)
	}
	if info.AvailableBytes != 420*1024 {
		t.Errorf("estimated available = %d", info.AvailableBytes)
	}

	for _, bad := range []string{"", "MemFree: 100 kB\n", "MemTotal: lots kB\n", "MemTotal: 0 kB\n"} {
		if _, err := ParseMemInfo(strings.NewReader(bad)); err == nil {
			t.Errorf("ParseMemInfo(%q) succeeded", bad)
		}
	}
}

func okVersion(v string) VersionFunc {
	return func(context.Context) (string, error) { return v, nil }
}

func fixedDisk(total, free uint64) func(string) (DiskStats, error) {
	return func(string) (DiskStats, error) { return DiskStats{TotalBytes: total, FreeBytes: free}, nil }
}

func TestSystemCheck(t *testing.T) {
	for _, tc := range []struct {
		name        string
		totalKB     string
		free        uint64
		pgErr       error
		wantMem     string
		wantDisk    string
		wantOverall string
	}{
		{"healthy", "16314484", 200 * gib, nil, CheckOK, CheckOK, CheckOK},
		{"below recommended memory", "6000000", 200 * gib, nil, CheckWarning, CheckOK, CheckWarning},
		{"below minimum memory", "3500000", 200 * gib, nil, CheckFailed, CheckOK, CheckFailed},
		// MemTotal excludes memory the kernel reserves, so hosts with 4 GB
		// and 8 GB installed report a little less.
		{"4 GB installed", "3900000", 200 * gib, nil, CheckWarning, CheckOK, CheckWarning},
		{"8 GB installed", "8069112", 200 * gib, nil, CheckOK, CheckOK, CheckOK},
		{"exactly the minimum", "4194304", 200 * gib, nil, CheckWarning, CheckOK, CheckWarning},
		{"low disk", "16314484", 5 * gib, nil, CheckOK, CheckWarning, CheckWarning},
		{"disk almost full", "16314484", gib / 2, nil, CheckOK, CheckFailed, CheckFailed},
		{"database down", "16314484", 200 * gib, errors.New("connection refused"), CheckOK, CheckOK, CheckFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pg := okVersion("18.1 ")
			if tc.pgErr != nil {
				pg = func(context.Context) (string, error) { return "", tc.pgErr }
			}
			checker := &SystemChecker{
				PostgresVersion:   pg,
				ClickHouseVersion: okVersion("25.12.1.1"),
				MemInfoPath:       writeFile(t, memInfo(tc.totalKB, "1000000")),
				DataDir:           "/var/lib/flowalyzer",
				StatFS:            fixedDisk(500*gib, tc.free),
			}
			res := checker.Run(context.Background())
			if res.Memory.Status != tc.wantMem || res.Disk.Status != tc.wantDisk || res.Status != tc.wantOverall {
				t.Errorf("memory %s, disk %s, overall %s; want %s, %s, %s",
					res.Memory.Status, res.Disk.Status, res.Status, tc.wantMem, tc.wantDisk, tc.wantOverall)
			}
			if (res.Memory.Status == CheckOK) != (res.Memory.Message == "") ||
				(res.Disk.Status == CheckOK) != (res.Disk.Message == "") {
				t.Errorf("messages: memory %q, disk %q", res.Memory.Message, res.Disk.Message)
			}
			if res.Disk.Path != "/var/lib/flowalyzer" || res.Disk.TotalBytes != 500*gib || res.Disk.FreeBytes != tc.free {
				t.Errorf("disk = %+v", res.Disk)
			}
			if len(res.Databases) != 2 {
				t.Fatalf("databases = %+v", res.Databases)
			}
			pgRes, chRes := res.Databases[0], res.Databases[1]
			if pgRes.Name != "PostgreSQL" || chRes.Name != "ClickHouse" ||
				chRes.Status != CheckOK || chRes.Version != "25.12.1.1" {
				t.Errorf("databases = %+v", res.Databases)
			}
			if tc.pgErr != nil {
				if pgRes.Status != CheckFailed || pgRes.Version != "" ||
					strings.Contains(pgRes.Message, "refused") || pgRes.Message == "" {
					t.Errorf("failed PostgreSQL check = %+v", pgRes)
				}
			} else if pgRes.Status != CheckOK || pgRes.Version != "18.1" {
				t.Errorf("PostgreSQL check = %+v", pgRes)
			}
		})
	}
}

func TestSystemCheckUnknowns(t *testing.T) {
	checker := &SystemChecker{
		MemInfoPath: filepath.Join(t.TempDir(), "missing"),
		DataDir:     "/data",
		StatFS:      func(string) (DiskStats, error) { return DiskStats{}, errors.ErrUnsupported },
	}
	res := checker.Run(context.Background())
	if res.Memory.Status != CheckUnknown || res.Disk.Status != CheckUnknown ||
		res.Databases[0].Status != CheckUnknown || res.Status != CheckOK {
		t.Errorf("result = %+v", res)
	}
}

func TestDiskCheckWithoutDataDir(t *testing.T) {
	checker := &SystemChecker{StatFS: fixedDisk(100*gib, 50*gib)}
	if res := checker.Run(context.Background()); res.Disk.Status != CheckUnknown {
		t.Errorf("disk = %+v", res.Disk)
	}
}

func TestDiskCheckWalksUpToAnExistingDirectory(t *testing.T) {
	var asked []string
	checker := &SystemChecker{
		MemInfoPath: writeFile(t, memInfo("16314484", "1")),
		DataDir:     "/srv/flowalyzer/data",
		StatFS: func(path string) (DiskStats, error) {
			asked = append(asked, path)
			if path != "/srv" {
				return DiskStats{}, fs.ErrNotExist
			}
			return DiskStats{TotalBytes: 100 * gib, FreeBytes: 50 * gib}, nil
		},
	}
	res := checker.Run(context.Background())
	if res.Disk.Status != CheckOK || res.Disk.Path != "/srv/flowalyzer/data" ||
		strings.Join(asked, ",") != "/srv/flowalyzer/data,/srv/flowalyzer,/srv" {
		t.Errorf("disk = %+v, asked %v", res.Disk, asked)
	}
}

func TestOSStatFS(t *testing.T) {
	stats, err := osStatFS(t.TempDir())
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("statfs is not supported on this operating system")
	}
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalBytes == 0 || stats.FreeBytes > stats.TotalBytes {
		t.Errorf("stats = %+v", stats)
	}
}

func TestFormatBytes(t *testing.T) {
	for n, want := range map[uint64]string{
		512:            "512 B",
		1536:           "1.5 KiB",
		4 << 30:        "4 GiB",
		3_900_000_000:  "3.6 GiB",
		16_706_031_616: "15.6 GiB",
		200 << 30:      "200 GiB",
		3 << 40:        "3 TiB",
	} {
		if got := FormatBytes(n); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
