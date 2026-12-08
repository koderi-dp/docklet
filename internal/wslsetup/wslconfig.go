package wslsetup

import (
	"errors"
	"fmt"
	"strings"

	"docklet/internal/model"
	"docklet/internal/wsldocker"
)

const wslConfigBackupSuffix = ".bak-before-docklet"

// bom is the byte order mark some editors put at the start of a file.
var bom = string(rune(0xFEFF))

type confChange struct{ section, key, value string }

// wslConfigChanges are the settings an existing .wslconfig lacks.
func wslConfigChanges(conf string) []confChange {
	var c []confChange
	if !mirroredRe.MatchString(conf) {
		c = append(c, confChange{"wsl2", "networkingMode", "mirrored"})
	}
	if !idleTimeoutRe.MatchString(conf) {
		c = append(c, confChange{"general", "instanceIdleTimeout", "-1"})
	}
	return c
}

// MergeWSLConfig returns .wslconfig text with mirrored networking and no idle
// shutdown set. Only what is missing is added; other sections, keys, comments and
// the file's line ends are kept. Applying it twice changes nothing more.
func MergeWSLConfig(existing string) string {
	changes := wslConfigChanges(existing)
	if len(changes) == 0 {
		return existing
	}
	body := strings.TrimPrefix(existing, bom)
	crlf := strings.Contains(body, "\r\n") || strings.TrimSpace(body) == ""
	for _, c := range changes {
		body = wsldocker.SetConfKey(body, c.section, c.key, c.value)
	}
	if crlf {
		body = strings.ReplaceAll(body, "\n", "\r\n")
	}
	if strings.HasPrefix(existing, bom) {
		body = bom + body
	}
	return body
}

// WSLConfigFix says what MergeWSLConfig would change in the user's .wslconfig. It
// reads only. Changes is empty when the file has both settings or does not exist
// (a missing file is created by the setup itself).
func WSLConfigFix(h Host) (model.WSLConfigFix, error) {
	path := wslConfigPath(h.Dirs())
	fix := model.WSLConfigFix{Path: path, Backup: path + wslConfigBackupSuffix, Changes: []string{}}
	if !h.Exists(path) {
		return fix, nil
	}
	raw, err := h.ReadFile(path)
	if err != nil {
		return fix, fmt.Errorf("%s could not be read: %w", path, err)
	}
	conf := string(raw)
	if strings.ContainsRune(conf, 0) {
		return fix, errors.New(path + " is not plain text (UTF-8), so it is left alone. Edit it by hand")
	}
	for _, c := range wslConfigChanges(conf) {
		fix.Changes = append(fix.Changes, fmt.Sprintf("[%s] %s=%s", c.section, c.key, c.value))
	}
	fix.After = strings.ReplaceAll(strings.TrimPrefix(MergeWSLConfig(conf), bom), "\r\n", "\n")
	return fix, nil
}

// ApplyWSLConfigFix makes the change WSLConfigFix describes. The file as it was is
// kept next to it first; a backup from an earlier time is not overwritten. WSL
// reads the file when it starts, so nothing is restarted here.
func ApplyWSLConfigFix(h Host) (model.WSLConfigFix, error) {
	fix, err := WSLConfigFix(h)
	if err != nil || len(fix.Changes) == 0 {
		return fix, err
	}
	raw, err := h.ReadFile(fix.Path)
	if err != nil {
		return fix, fmt.Errorf("%s could not be read: %w", fix.Path, err)
	}
	if !h.Exists(fix.Backup) {
		if err := h.CreateFile(fix.Backup, raw); err != nil {
			return fix, fmt.Errorf("the backup %s could not be written, so nothing was changed: %w", fix.Backup, err)
		}
	}
	if err := h.WriteFile(fix.Path, []byte(MergeWSLConfig(string(raw)))); err != nil {
		return fix, fmt.Errorf("%s could not be written: %w", fix.Path, err)
	}
	return fix, nil
}
