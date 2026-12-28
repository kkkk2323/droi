package app

import (
	"encoding/base64"
	"path"
	"strings"
)

// loadWorkstreamImageFile reads a document:// image's original bytes and
// file name for dragging it out of the window. The name is the base name
// only, never a local path.
func (a *App) loadWorkstreamImageFile(sessionID, rawURL string) ([]byte, string, error) {
	kind, rel, ok := parseWorkstreamLink(rawURL)
	if !ok || kind != "document" || !isWorkstreamImagePath(rel) {
		return nil, "", errNotWorkstreamImage
	}
	gw := a.cfg.Gateway
	wsID := a.workstreamIDForSession(sessionID)
	if gw == nil || wsID == "" {
		return nil, "", errNotWorkstreamImage
	}
	file, err := gw.ReadWorkstreamFile(a.ctx, wsID, rel)
	if err != nil {
		return nil, "", err
	}
	var data []byte
	if strings.EqualFold(file.Encoding, "base64") {
		data, err = base64.StdEncoding.DecodeString(file.Content)
		if err != nil {
			return nil, "", err
		}
	} else {
		data = []byte(file.Content)
	}
	return data, path.Base(strings.ReplaceAll(rel, "\\", "/")), nil
}
