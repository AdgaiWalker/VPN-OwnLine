package main

import (
	"github.com/AdgaiWalker/VPN-OwnLine/go/pkg/desktopapp"
)

const Version = desktopapp.Version

// App embeds desktopapp.App so Wails exposes window.go.main.App.<Method> on all platforms.
type App struct {
	*desktopapp.App
}

func NewApp() *App {
	return &App{App: desktopapp.New()}
}
