package wsldocker

import "strings"

// EnableSystemd returns wsl.conf text with systemd=true in the [boot] section.
// Other sections, keys and comments are kept; applying it twice changes nothing more.
func EnableSystemd(conf string) string { return SetConfKey(conf, "boot", "systemd", "true") }

// SetDefaultUser returns wsl.conf text with default=<user> in the [user] section,
// keeping everything else. Applying it twice changes nothing more.
func SetDefaultUser(conf, user string) string { return SetConfKey(conf, "user", "default", user) }

// SetConfKey sets key=value in [section] of wsl.conf or .wslconfig text (line ends become LF): an existing key is
// replaced, a missing one is added after the last line of the section, and a
// missing section is appended.
func SetConfKey(conf, section, key, value string) string {
	entry := key + "=" + value
	header := "[" + section + "]"
	conf = strings.ReplaceAll(conf, "\r\n", "\n")
	if strings.TrimSpace(conf) == "" {
		return header + "\n" + entry + "\n"
	}
	lines := strings.Split(strings.TrimRight(conf, "\n"), "\n")
	start, next := -1, len(lines) // index of the section header and of the section after it
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "[") {
			continue
		}
		if start < 0 && strings.EqualFold(t, header) {
			start = i
		} else if start >= 0 && next == len(lines) {
			next = i
		}
	}
	if start < 0 {
		return strings.Join(lines, "\n") + "\n\n" + header + "\n" + entry + "\n"
	}
	at := start + 1 // insert after the last non-blank line of the section
	for i := start + 1; i < next; i++ {
		if k, _, ok := strings.Cut(lines[i], "="); ok && strings.EqualFold(strings.TrimSpace(k), key) {
			lines[i] = entry
			return strings.Join(lines, "\n") + "\n"
		}
		if strings.TrimSpace(lines[i]) != "" {
			at = i + 1
		}
	}
	out := append(append(append([]string{}, lines[:at]...), entry), lines[at:]...)
	return strings.Join(out, "\n") + "\n"
}
