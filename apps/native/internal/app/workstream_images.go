package app

import (
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
)

// loadWorkstreamImageWithBytes reads a document:// image once and returns
// its decoded bitmap, original bytes and base file name for dragging it out.
// The name is never a local path.
func (a *App) loadWorkstreamImageWithBytes(sessionID, rawURL string) (ui.ImageSource, []byte, string, error) {
	kind, rel, ok := parseWorkstreamLink(rawURL)
	if !ok || kind != "document" || !isWorkstreamImagePath(rel) {
		return nil, nil, "", errNotWorkstreamImage
	}
	gw := a.cfg.Gateway
	wsID := a.workstreamIDForSession(sessionID)
	if gw == nil || wsID == "" {
		return nil, nil, "", errNotWorkstreamImage
	}
	file, err := gw.ReadWorkstreamFile(a.ctx, wsID, rel)
	if err != nil {
		return nil, nil, "", err
	}
	data, err := decodeSharedFileContent(file)
	if err != nil {
		return nil, nil, "", err
	}
	src, err := decodeWorkstreamImage(data)
	if err != nil {
		return nil, nil, "", err
	}
	return src, data, path.Base(strings.ReplaceAll(rel, "\\", "/")), nil
}
