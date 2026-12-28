package app

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
)

// decodeWorkstreamImage decodes an image after the shared pixel check; tests
// replace it to count calls.
var decodeWorkstreamImage = sessionview.DecodeImageBitmap

// decodeSharedFileContent returns the raw bytes of a shared file, decoding
// the base64 the Host uses for binary files.
func decodeSharedFileContent(file gateway.SharedFileContent) ([]byte, error) {
	if strings.EqualFold(file.Encoding, "base64") {
		return base64.StdEncoding.DecodeString(file.Content)
	}
	return []byte(file.Content), nil
}

// sharedFileText returns a shared file's text, decoding base64 when it is
// valid UTF-8 text, and reports false for binary content.
func sharedFileText(file gateway.SharedFileContent) (string, bool) {
	if strings.EqualFold(file.Encoding, "base64") {
		raw, err := base64.StdEncoding.DecodeString(file.Content)
		if err != nil || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 || bytes.HasPrefix(raw, []byte("%PDF-")) {
			return "", false
		}
		return string(raw), true
	}
	if bytes.HasPrefix([]byte(file.Content), []byte("%PDF-")) {
		return "", false
	}
	return file.Content, true
}

// workstreamFileTooLarge reports whether the Host refused a file for
// exceeding its size limit, before reading it.
func workstreamFileTooLarge(err error) bool {
	var status *gateway.StatusError
	return errors.As(err, &status) && status.Status == http.StatusBadRequest &&
		strings.Contains(status.Message, " exceeds ") && strings.HasSuffix(status.Message, " bytes.")
}

// localSharedFilePath is the path of rel in the Workstream's Shared Folder
// on this computer, or "" when this window follows another computer or
// cannot open paths with the desktop's default application.
func (a *App) localSharedFilePath(wsID, rel string) string {
	if a.following() || a.cfg.OpenPath == nil {
		return ""
	}
	w := a.findWorkstream(wsID)
	if w == nil || w.SharedFolder == "" {
		return ""
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || clean == ".." || filepath.IsAbs(clean) ||
		strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.Join(w.SharedFolder, clean)
}
