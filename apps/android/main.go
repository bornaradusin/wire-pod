package main

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/kercre123/wire-pod/chipper/pkg/initwirepod"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/autostart"
	wirepod_stt "github.com/kercre123/wire-pod/chipper/pkg/wirepod/stt/pick"
	"github.com/wlynxg/anet"
)

var DataPath string

func IsConnedToWifi() bool {
	ifaces, _ := anet.Interfaces()
	for _, iface := range ifaces {
		if iface.Name == "wlan0" {
			addrs, _ := anet.InterfaceAddrsByInterface(&iface)
			return len(addrs) > 0
		}
	}
	return false
}

func main() {
	myApp := app.NewWithID("com.bornaradusin.wirepod")
	myApp.Settings().SetTheme(theme.DarkTheme())
	DataPath = filepath.Dir(myApp.Storage().RootURI().Path())
	logger.Println("DATAPATH: " + DataPath)
	// always unpacked again, so the page and scripts match this version of the app
	DeleteStaticContent()
	if err := DoUnzip(); err != nil {
		logger.Println("Couldn't unpack the app's files: " + err.Error())
	}
	vars.AndroidPath = DataPath
	vars.Packaged = true
	// Android doesn't let an app open by itself after the phone restarts (wire-pod lives in its window)
	autostart.App = &autostart.Hook{Kind: "android",
		Note: "Android doesn't let apps start by themselves after the phone restarts: open Wally WirePod once after a restart. While it's open it keeps running in the background, also with the screen off."}
	PodWindow(myApp)
	myApp.Run()
}

const webPort = "8080"

func PodWindow(myApp fyne.App) {
	window := myApp.NewWindow("wire-pod")
	window.SetMaster()

	status := widget.NewLabel("")
	status.Wrapping = fyne.TextWrapWord
	status.Alignment = fyne.TextAlignCenter
	other := widget.NewLabel("")
	other.Wrapping = fyne.TextWrapWord
	other.Alignment = fyne.TextAlignCenter

	// localhost, not the Wi-Fi address: Chrome only allows Bluetooth on a page like this one from localhost
	open := widget.NewButton("Open wire-pod", func() {
		myApp.OpenURL(&url.URL{Scheme: "http", Host: "localhost:" + webPort, Path: "/"})
	})
	open.Importance = widget.HighImportance
	open.Disable()
	stop := widget.NewButton("Stop wire-pod and close", func() { os.Exit(0) })

	title := widget.NewLabelWithStyle("wire-pod "+vars.Version, fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	help := widget.NewLabel("Tap Open wire-pod to set up your robot and change his settings. " +
		"Keep this phone on your home Wi-Fi and leave the app running: your robot needs it to understand you. " +
		"Swiping the app away stops it.")
	help.Wrapping = fyne.TextWrapWord

	window.SetContent(container.NewVScroll(container.NewVBox(
		title, status, open, other, widget.NewSeparator(), help, widget.NewSeparator(), stop,
	)))
	window.Show()

	go func() {
		status.SetText("This phone isn't on Wi-Fi. Connect it to the Wi-Fi your robot uses.")
		for !IsConnedToWifi() {
			time.Sleep(2 * time.Second)
		}
		status.SetText("Starting...")
		go func() {
			for !webUp() {
				time.Sleep(500 * time.Millisecond)
			}
			status.SetText("wire-pod is running.")
			open.Enable()
			for {
				if IsConnedToWifi() {
					other.SetText("From other devices: http://" + vars.GetOutboundIP().String() + ":" + webPort)
				} else {
					other.SetText("Not on Wi-Fi: your robot can't reach this phone now.")
				}
				time.Sleep(15 * time.Second)
			}
		}()
		initwirepod.StartFromProgramInit(wirepod_stt.Init, wirepod_stt.STT, wirepod_stt.Name)
		status.SetText("wire-pod stopped. Close the app and open it again.")
		open.Disable()
	}()
}

func webUp() bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+webPort, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func DeleteStaticContent() {
	os.RemoveAll(filepath.Join(DataPath, "/static"))
}

func DoUnzip() error {
	return UnzipBytes(staticZip, filepath.Join(DataPath, "/static/"))
}

func UnzipBytes(zipBytes []byte, destDir string) error {
	reader, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return err
	}

	for _, file := range reader.File {
		path := filepath.Join(destDir, file.Name)
		if file.FileInfo().IsDir() {
			os.MkdirAll(path, os.ModePerm)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), os.ModePerm); err != nil {
			return err
		}

		outFile, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, file.Mode())
		if err != nil {
			return err
		}

		rc, err := file.Open()
		if err != nil {
			outFile.Close()
			return err
		}

		_, err = io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()

		if err != nil {
			return err
		}
	}

	return nil
}

//go:embed static.zip
var staticZip []byte
