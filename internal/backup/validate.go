package backup

import (
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jlbyh2o/Eddymeter/internal/auth"
	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces"
	"github.com/jlbyh2o/Eddymeter/internal/labels"
	"github.com/jlbyh2o/Eddymeter/internal/savedviews"
	"github.com/jlbyh2o/Eddymeter/internal/settings"
	"github.com/jlbyh2o/Eddymeter/internal/snmp"
	"github.com/jlbyh2o/Eddymeter/internal/tlscert"
)

// Limits on what a backup may hold, well above what an install uses.
const (
	maxUsers      = 10_000
	maxDevices    = 10_000
	maxInterfaces = 100_000
	maxLabels     = 100_000
	maxViews      = 100_000
)

// validate checks a backup's configuration, normalizing it as the
// application would, so that restoring it can only fail for reasons outside
// the file. Its messages name what is wrong.
func validate(d *Data, sec *Secrets) error {
	if err := validateSettings(d, sec); err != nil {
		return err
	}
	users, err := validateUsers(d, sec)
	if err != nil {
		return err
	}
	if err := validateDevices(d, sec); err != nil {
		return err
	}
	if err := validateLabels(d); err != nil {
		return err
	}
	if err := validateViews(d, users); err != nil {
		return err
	}
	for table, last := range d.IDSequences {
		limit, ok := sequenceLimits[table]
		if !ok || last < 0 || last > limit {
			return invalid("The backup's ID sequences are not valid.")
		}
	}
	if d.TLSCertificate != nil {
		if sec.TLSPrivateKey == "" {
			return invalid("The backup's TLS certificate has no private key.")
		}
		if err := tlscert.CheckPair(d.TLSCertificate.CertificatePEM, sec.TLSPrivateKey); err != nil {
			return invalid("The backup's TLS certificate can't be used: %v.", err)
		}
	} else if sec.TLSPrivateKey != "" {
		return invalid("The backup has a TLS private key without a certificate.")
	}
	return nil
}

func validateSettings(d *Data, sec *Secrets) error {
	st := d.Settings
	st.ReferenceData.MaxMindLicenseKey = sec.MaxMindLicenseKey
	st.ReferenceData.IPinfoToken = sec.IPinfoToken
	st.ReferenceData.IP2LocationToken = sec.IP2LocationToken
	normalized, err := settings.Validate(st)
	if err != nil {
		return invalid("The backup's settings are not valid: %v.", err)
	}
	d.Settings = normalized
	return nil
}

// validateUsers checks the users and returns them by ID.
func validateUsers(d *Data, sec *Secrets) (map[int64]bool, error) {
	if len(d.Users) == 0 {
		return nil, invalid("The backup has no user accounts.")
	}
	if len(d.Users) > maxUsers {
		return nil, invalid("The backup has too many user accounts.")
	}
	ids := map[int64]bool{}
	names := map[string]bool{}
	admins := 0
	for i := range d.Users {
		u := &d.Users[i]
		u.Username = auth.NormalizeUsername(u.Username)
		where := fmt.Sprintf("user %q", u.Username)
		if err := auth.ValidateUsername(u.Username); err != nil {
			return nil, invalid("A user in the backup is not valid: %v.", err)
		}
		switch {
		case u.ID <= 0 || ids[u.ID]:
			return nil, invalid("The ID of %s is missing or used twice.", where)
		case names[u.Username]:
			return nil, invalid("The username %q is used twice.", u.Username)
		case !auth.Role(u.Role).Valid():
			return nil, invalid("The role of %s is not valid.", where)
		case !strings.HasPrefix(u.PasswordHash, "$argon2id$"):
			return nil, invalid("The password hash of %s is not valid.", where)
		case !validText(u.DisplayName, auth.MaxDisplayNameLength):
			return nil, invalid("The display name of %s is not valid.", where)
		}
		u.DisplayName = strings.TrimSpace(u.DisplayName)
		ids[u.ID] = true
		names[u.Username] = true
		if u.Role == string(auth.RoleAdmin) {
			admins++
		}

		key, hasKey := sec.TOTP[u.ID]
		if u.TwoFactor == nil {
			if hasKey {
				return nil, invalid("The backup has a two-factor key for %s, who doesn't use two-factor.", where)
			}
			continue
		}
		if !hasKey || len(key) < 10 || len(key) > 64 {
			return nil, invalid("The two-factor key of %s is missing or not valid.", where)
		}
		if u.TwoFactor.LastStep < 0 {
			return nil, invalid("The two-factor state of %s is not valid.", where)
		}
		codes := map[string]bool{}
		for _, c := range u.TwoFactor.RecoveryCodes {
			if len(c.Hash) != 32 || codes[string(c.Hash)] {
				return nil, invalid("A recovery code of %s is not valid.", where)
			}
			codes[string(c.Hash)] = true
		}
	}
	for id := range sec.TOTP {
		if !ids[id] {
			return nil, invalid("The backup has a two-factor key for a user it doesn't have.")
		}
	}
	if admins == 0 {
		return nil, invalid("The backup has no admin account.")
	}
	return ids, nil
}

func validateDevices(d *Data, sec *Secrets) error {
	if len(d.Devices) > maxDevices {
		return invalid("The backup has too many devices.")
	}
	ids := map[uint32]bool{}
	addrs := map[netip.Addr]bool{}
	names := map[string]bool{}
	total := 0
	for i := range d.Devices {
		dev := &d.Devices[i]
		addr, err := netip.ParseAddr(strings.TrimSpace(dev.Address))
		if err != nil || addr.Zone() != "" {
			return invalid("The address of a device in the backup, %q, is not valid.", dev.Address)
		}
		addr = addr.Unmap()
		dev.Address = addr.String()
		where := fmt.Sprintf("device %q", deviceLabel(*dev))
		switch {
		case dev.ID == 0 || dev.ID > math.MaxInt32 || ids[dev.ID]:
			return invalid("The ID of %s is missing or used twice.", where)
		case addrs[addr]:
			return invalid("The address %s is used by two devices.", addr)
		case !devices.Status(dev.Status).Valid():
			return invalid("The status of %s is not valid.", where)
		}
		ids[dev.ID] = true
		addrs[addr] = true
		if dev.Name != "" || dev.Status == string(devices.StatusApproved) {
			name, err := devices.NormalizeName(dev.Name)
			if err != nil {
				return invalid("The name of %s is not valid: %v.", where, err)
			}
			dev.Name = name
			if names[strings.ToLower(name)] {
				return invalid("The device name %q is used twice.", name)
			}
			names[strings.ToLower(name)] = true
		}
		if dev.VendorHint, err = devices.NormalizeVendorHint(dev.VendorHint); err != nil {
			return invalid("The vendor of %s is not valid: %v.", where, err)
		}
		if dev.DirectionFrom != "" {
			dir, err := devices.ParseDirectionFrom(dev.DirectionFrom)
			if err != nil {
				return invalid("The traffic direction setting of %s is not valid.", where)
			}
			dev.DirectionFrom = string(dir)
		}
		if !validText(dev.Protocol, 64) {
			return invalid("The protocol of %s is not valid.", where)
		}
		total += len(dev.Interfaces)
		if total > maxInterfaces {
			return invalid("The backup has too many interfaces.")
		}
		if err := validateInterfaces(dev, where); err != nil {
			return err
		}
		if err := validateSNMP(dev, sec, where); err != nil {
			return err
		}
		if err := validateDismissedPrefixes(dev, where); err != nil {
			return err
		}
	}
	for id := range sec.SNMP {
		if !ids[id] {
			return invalid("The backup has SNMP credentials for a device it doesn't have.")
		}
	}
	return nil
}

// maxDismissedPrefixes is the most dismissed prefixes a device can have in
// a backup.
const maxDismissedPrefixes = 10_000

func validateDismissedPrefixes(dev *Device, where string) error {
	if len(dev.DismissedPrefixes) > maxDismissedPrefixes {
		return invalid("The backup has too many dismissed prefixes for %s.", where)
	}
	seen := map[netip.Prefix]bool{}
	for i := range dev.DismissedPrefixes {
		dp := &dev.DismissedPrefixes[i]
		p, err := labels.ParseCIDR(dp.Prefix)
		if err != nil || !strings.Contains(dp.Prefix, "/") {
			return invalid("A dismissed prefix of %s, %q, is not valid.", where, dp.Prefix)
		}
		if seen[p] {
			return invalid("The dismissed prefix %s is listed twice for %s.", p, where)
		}
		seen[p] = true
		dp.Prefix = p.String()
	}
	return nil
}

func validateInterfaces(dev *Device, where string) error {
	seen := map[uint32]bool{}
	names := map[string]bool{}
	validRole := func(r string) bool { return r == "" || interfaces.Role(r).Valid() }
	for i := range dev.Interfaces {
		f := &dev.Interfaces[i]
		at := fmt.Sprintf("interface %d of %s", f.IfIndex, where)
		if f.IfIndex == 0 || seen[f.IfIndex] {
			return invalid("An interface of %s has a missing or repeated ifIndex.", where)
		}
		seen[f.IfIndex] = true
		if f.Name != "" {
			name, err := interfaces.NormalizeName(f.Name)
			if err != nil {
				return invalid("The name of %s is not valid: %v.", at, err)
			}
			f.Name = name
			if names[strings.ToLower(name)] {
				return invalid("The interface name %q is used twice on %s.", name, where)
			}
			names[strings.ToLower(name)] = true
		}
		switch {
		case !validRole(f.Role) || !validRole(f.SuggestedRole):
			return invalid("The role of %s is not valid.", at)
		case (f.Role == "") != (f.RoleSource == ""),
			f.RoleSource != "" && f.RoleSource != "suggested" && f.RoleSource != "manual",
			f.RoleSource == "suggested" && f.Role != f.SuggestedRole:
			return invalid("The role of %s is not valid.", at)
		case f.Flows < 0 || f.Bytes < 0 || f.PublicBytes < 0 || f.PrivateBytes < 0 || f.ClassifiedFlows < 0,
			f.SNMPSpeed != nil && *f.SNMPSpeed < 0:
			return invalid("The traffic counts of %s are not valid.", at)
		case !validText(f.SuggestionReason, 1000),
			f.SNMPName != nil && !utf8.ValidString(*f.SNMPName),
			f.SNMPDescription != nil && !utf8.ValidString(*f.SNMPDescription):
			return invalid("The details of %s are not valid.", at)
		}
	}
	return nil
}

func validateSNMP(dev *Device, sec *Secrets, where string) error {
	ss, hasSecrets := sec.SNMP[dev.ID]
	if dev.SNMP == nil {
		if hasSecrets {
			return invalid("The backup has SNMP credentials for %s, which doesn't use SNMP.", where)
		}
		return nil
	}
	c := dev.SNMP
	if c.Port < 1 || c.Port > math.MaxUint16 {
		return invalid("The SNMP port of %s is not valid.", where)
	}
	in := snmp.Settings{
		Enabled: c.Enabled,
		Port:    uint16(c.Port),
		Credentials: snmp.Credentials{
			Version:       snmp.Version(c.Version),
			Community:     ss.Community,
			SecurityLevel: snmp.SecurityLevel(c.SecurityLevel),
			Username:      c.Username,
			AuthProtocol:  snmp.AuthProtocol(c.AuthProtocol),
			AuthKey:       ss.AuthKey,
			PrivProtocol:  snmp.PrivProtocol(c.PrivProtocol),
			PrivKey:       ss.PrivKey,
		},
	}
	if c.Target != "" {
		target, err := netip.ParseAddr(c.Target)
		if err != nil {
			return invalid("The SNMP address of %s is not valid.", where)
		}
		in.Target = target
	}
	out, err := in.Normalize()
	if err != nil {
		return invalid("The SNMP settings of %s are not valid: %v.", where, err)
	}
	c.Version = string(out.Version)
	c.SecurityLevel = string(out.SecurityLevel)
	c.Username = out.Username
	c.AuthProtocol = string(out.AuthProtocol)
	c.PrivProtocol = string(out.PrivProtocol)
	c.Target = ""
	if out.Target.IsValid() {
		c.Target = out.Target.String()
	}
	if sec.SNMP == nil {
		sec.SNMP = map[uint32]SNMPSecrets{}
	}
	sec.SNMP[dev.ID] = SNMPSecrets{Community: out.Community, AuthKey: out.AuthKey, PrivKey: out.PrivKey}
	return nil
}

func validateLabels(d *Data) error {
	if len(d.SubnetLabels) > maxLabels {
		return invalid("The backup has too many subnet labels.")
	}
	ids := map[int32]bool{}
	names := map[string]bool{}
	cidrs := map[netip.Prefix]bool{}
	for i := range d.SubnetLabels {
		l := &d.SubnetLabels[i]
		l.Name = strings.TrimSpace(l.Name)
		l.Description = strings.TrimSpace(l.Description)
		where := fmt.Sprintf("subnet label %q", l.Name)
		switch {
		case l.ID <= 0 || ids[l.ID]:
			return invalid("The ID of %s is missing or used twice.", where)
		case l.Name == "" || !validText(l.Name, labels.MaxNameLength):
			return invalid("The name of %s is not valid.", where)
		case !validText(l.Description, labels.MaxDescriptionLength):
			return invalid("The description of %s is not valid.", where)
		case names[labels.NameKey(l.Name)]:
			return invalid("The subnet label name %q is used twice.", l.Name)
		case len(l.CIDRs) > labels.MaxCIDRsPerLabel:
			return invalid("The %s has too many networks.", where)
		}
		ids[l.ID] = true
		names[labels.NameKey(l.Name)] = true
		for j, s := range l.CIDRs {
			p, err := labels.ParseCIDR(s)
			if err != nil {
				return invalid("A network of %s is not valid: %v.", where, err)
			}
			if cidrs[p] {
				return invalid("The network %s is in more than one subnet label.", p)
			}
			cidrs[p] = true
			l.CIDRs[j] = p.String()
		}
	}
	return nil
}

func validateViews(d *Data, users map[int64]bool) error {
	if len(d.SavedViews) > maxViews {
		return invalid("The backup has too many saved views.")
	}
	ids := map[int64]bool{}
	type ownerName struct {
		owner int64
		name  string
	}
	names := map[ownerName]bool{}
	for i := range d.SavedViews {
		v := &d.SavedViews[i]
		name, err := savedviews.CleanName(v.Name)
		if err != nil {
			return invalid("The name of a saved view in the backup is not valid: %v.", err)
		}
		v.Name = name
		where := fmt.Sprintf("saved view %q", v.Name)
		switch {
		case v.ID <= 0 || ids[v.ID]:
			return invalid("The ID of %s is missing or used twice.", where)
		case v.OwnerID != nil && !users[*v.OwnerID]:
			return invalid("The owner of %s is not in the backup.", where)
		case v.OwnerID == nil && !v.Shared:
			return invalid("The %s has no owner and isn't shared.", where)
		}
		ids[v.ID] = true
		var owner int64
		if v.OwnerID != nil {
			owner = *v.OwnerID
		}
		key := ownerName{owner, savedviews.NameKey(v.Name)}
		if v.OwnerID != nil && names[key] {
			return invalid("Two saved views of the same user are named %q.", v.Name)
		}
		names[key] = true
		state, err := savedviews.ValidateState(v.State)
		if err != nil {
			return invalid("The %s is not valid: %v.", where, err)
		}
		v.State = state
	}
	return nil
}

// validText reports whether s is valid UTF-8 of at most max characters.
func validText(s string, maxLen int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxLen && !slices.Contains([]byte(s), 0)
}
