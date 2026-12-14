package main

import (
	"embed"
	"log"
	"os"

	"wisp/internal/secure"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed LICENSE
var licenseText string

//go:embed THIRD_PARTY_NOTICES.txt
var thirdPartyNotices string

func (a *App) GetLicenseNotices() string {
	return licenseText + "\n" + thirdPartyNotices
}

func hasArg(name string) bool {
	for _, a := range os.Args[1:] {
		if a == name {
			return true
		}
	}
	return false
}

func main() {
	if !secure.Enabled() {
		log.Fatal("Wisp Desktop requires Windows data protection (DPAPI)")
	}
	app := NewApp()

	app.startHidden = hasArg("--background")

	err := wails.Run(&options.App{
		Title:       "Wisp",
		Width:       1200,
		Height:      800,
		MinWidth:    900,
		MinHeight:   600,
		StartHidden: app.startHidden,
		AssetServer: &assetserver.Options{Assets: assets},
		OnStartup:   app.startup,
		OnDomReady:  app.domReady,
		OnShutdown:  app.shutdown,

		OnBeforeClose: app.beforeClose,

		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "e3b0c442-98fc-4f1c-9c13-7a1d5e0b6a42",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) { app.showWindow() },
		},
		Bind: []interface{}{app},
	})
	if err != nil {
		log.Fatal(err)
	}
}
