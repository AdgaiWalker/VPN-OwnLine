package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

func main() {
	selfCheck := flag.Bool("self-check", false, "run headless desktop binding self-check and exit")
	flag.Parse()

	app := NewApp()
	if *selfCheck {
		defer app.Shutdown(nil)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(app.Doctor())
		return
	}

	assets, err := fs.Sub(embeddedFrontend, "frontend_dist")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load embedded desktop UI: %v\n", err)
		os.Exit(1)
	}

	err = wails.Run(&options.App{
		Title:     "Evergreen OwnLine",
		Width:     1080,
		Height:    740,
		MinWidth:  860,
		MinHeight: 620,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup:  app.Startup,
		OnShutdown: app.Shutdown,
		Bind: []interface{}{
			app,
		},
		Mac: &mac.Options{
			TitleBar:             mac.TitleBarDefault(),
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			About: &mac.AboutInfo{
				Title:   "Evergreen OwnLine",
				Message: "Personal encrypted network setup and control companion (" + Version + ")",
				Icon:    appIcon,
			},
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			DisableWindowIcon:    false,
			Theme:                windows.SystemDefault,
		},
		Linux: &linux.Options{
			Icon:                appIcon,
			WindowIsTranslucent: false,
			ProgramName:         "Evergreen OwnLine",
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "desktop runtime error: %v\n", err)
		os.Exit(1)
	}
}
