// Package assets 内嵌的资源：程序图标和 logo。界面上的小图标不用图片，取系统自带的图标字体（见 ui/icons.go）。
package assets

import (
	_ "embed"
)

//go:embed huaci.ico
var ico []byte

//go:embed logo.png
var logo []byte

// ICO 程序图标（.ico 文件内容）。
func ICO() []byte { return ico }

// Logo 程序的 logo（PNG）。
func Logo() []byte { return logo }
