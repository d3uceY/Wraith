//go:build darwin

package tray

import (
	"github.com/gogpu/systray"

	"github.com/d3uceY/Wraith/internal/assets"
)

func setIcon(t *systray.SystemTray) {
	t.SetTemplateIcon(assets.IconTemplatePNG)
}
