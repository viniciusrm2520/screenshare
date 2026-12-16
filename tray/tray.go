// Package tray puts ScreenShare in the notification area: open the site,
// see whether the helper is serving pages, turn Modo Servidor on/off, quit.
package tray

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"os/exec"
	"runtime"
	"sync/atomic"
	"time"

	"fyne.io/systray"
	"github.com/fogleman/gg"

	"screenshare/helper"
)

// Options for Run.
type Options struct {
	// The site to open; read each time, since it can change.
	SiteURL func() string
	// "Alterar URL do site…": shows the dialog, saves, applies. Blocks.
	OnChangeSite func()
	Status       *helper.Status
	// Called once the tray is up (start servers, open the browser...).
	OnReady func()
	OnQuit  func()
	// Modo Servidor checkbox: its saved state, called with the new state
	// on each click, and a status line polled every 2 s.
	ServerMode   bool
	OnServerMode func(on bool)
	ServerStatus func() string
}

// Run blocks until the user quits from the tray menu.
func Run(o Options) {
	systray.Run(func() { onReady(o) }, func() {
		if o.OnQuit != nil {
			o.OnQuit()
		}
	})
}

func onReady(o Options) {
	systray.SetIcon(Icon())
	systray.SetTitle("ScreenShare")
	systray.SetTooltip("ScreenShare – " + o.SiteURL())

	open := systray.AddMenuItem("Abrir ScreenShare", "Abre o site no navegador")
	open.SetIcon(screenIcon())
	changeSite := systray.AddMenuItem("Alterar URL do site…", "Muda o site que o ScreenShare abre")
	changeSite.SetIcon(linkIcon())
	if o.OnChangeSite == nil {
		changeSite.Hide()
	}
	systray.AddSeparator()
	status := systray.AddMenuItem("Helper: iniciando…", "")
	status.Disable()
	systray.AddSeparator()
	server := systray.AddMenuItemCheckbox("Modo Servidor", "Hospeda o site e o relay TURN neste computador", o.ServerMode)
	serverStatus := systray.AddMenuItem("", "")
	serverStatus.Disable()
	if o.ServerStatus == nil {
		serverStatus.Hide()
	} else {
		serverStatus.SetTitle(o.ServerStatus())
	}
	systray.AddSeparator()
	quit := systray.AddMenuItem("Sair", "Fecha o ScreenShare")
	quit.SetIcon(exitIcon())

	if o.OnReady != nil {
		go o.OnReady()
	}
	// One worker, so the server follows the clicks in order.
	serverClicks := make(chan bool, 16)
	var changing atomic.Bool
	go func() {
		for on := range serverClicks {
			if o.OnServerMode != nil {
				o.OnServerMode(on)
			}
		}
	}()
	go func() {
		for {
			select {
			case <-open.ClickedCh:
				OpenBrowser(o.SiteURL())
			case <-changeSite.ClickedCh:
				// One dialog at a time; clicks while it's open are dropped.
				if changing.CompareAndSwap(false, true) {
					go func() {
						defer changing.Store(false)
						o.OnChangeSite()
						systray.SetTooltip("ScreenShare – " + o.SiteURL())
					}()
				}
			case <-server.ClickedCh:
				if server.Checked() {
					server.Uncheck()
				} else {
					server.Check()
				}
				serverClicks <- server.Checked()
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
	go func() {
		for range time.Tick(2 * time.Second) {
			if o.ServerStatus != nil {
				serverStatus.SetTitle(o.ServerStatus())
			}
			st := o.Status
			if st == nil {
				continue
			}
			pages := atomic.LoadInt32(&st.Pages)
			text := "Helper: aguardando o site"
			if pages > 0 {
				text = fmt.Sprintf("Helper: conectado (%d %s)", pages, plural(pages, "aba", "abas"))
			}
			if !st.Overlay && !st.Control {
				text += " – sem marcações/controle neste sistema"
			}
			status.SetTitle(text)
		}
	}()
}

func plural(n int32, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// OpenBrowser opens url in the default browser.
func OpenBrowser(url string) {
	switch runtime.GOOS {
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		exec.Command("open", url).Start()
	default:
		exec.Command("xdg-open", url).Start()
	}
}

// Icon draws the tray icon (a screen with a pointer) and returns it as .ico
// on Windows, .png elsewhere.
func Icon() []byte {
	const s = 64
	dc := gg.NewContext(s, s)
	dc.SetHexColor("#14b8a6")
	dc.DrawRoundedRectangle(2, 2, s-4, s-4, 14)
	dc.Fill()
	dc.SetHexColor("#0b1220")
	dc.DrawRoundedRectangle(12, 15, 40, 26, 4)
	dc.Fill()
	dc.DrawRectangle(28, 41, 8, 6)
	dc.Fill()
	dc.DrawRoundedRectangle(20, 46, 24, 4, 2)
	dc.Fill()
	dc.SetHexColor("#ffffff")
	dc.MoveTo(30, 20)
	dc.LineTo(30, 37)
	dc.LineTo(34, 33)
	dc.LineTo(38, 39)
	dc.LineTo(40, 38)
	dc.LineTo(36, 32)
	dc.LineTo(42, 31)
	dc.ClosePath()
	dc.Fill()
	return encodeIcon(dc.Image(), s)
}

// encodeIcon returns a square image as .ico on Windows, .png elsewhere.
func encodeIcon(img image.Image, size byte) []byte {
	var buf bytes.Buffer
	png.Encode(&buf, img)
	if runtime.GOOS != "windows" {
		return buf.Bytes()
	}
	// An .ico may hold a PNG image directly (Vista+).
	var ico bytes.Buffer
	binary.Write(&ico, binary.LittleEndian, []uint16{0, 1, 1})
	ico.Write([]byte{size, size, 0, 0})
	binary.Write(&ico, binary.LittleEndian, []uint16{1, 32})
	binary.Write(&ico, binary.LittleEndian, []uint32{uint32(buf.Len()), 22})
	ico.Write(buf.Bytes())
	return ico.Bytes()
}
