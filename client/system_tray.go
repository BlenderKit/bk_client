/*##### BEGIN GPL LICENSE BLOCK #####

  This program is free software; you can redistribute it and/or
  modify it under the terms of the GNU General Public License
  as published by the Free Software Foundation; either version 2
  of the License, or (at your option) any later version.

  This program is distributed in the hope that it will be useful,
  but WITHOUT ANY WARRANTY; without even the implied warranty of
  MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
  GNU General Public License for more details.

  You should have received a copy of the GNU General Public License
  along with this program; if not, write to the Free Software Foundation,
  Inc., 51 Franklin Street, Fifth Floor, Boston, MA 02110-1301, USA.

##### END GPL LICENSE BLOCK #####*/

package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"fyne.io/systray"
)

// runTray shows the Blendkit-Client system tray icon and blocks until the user
// quits from its menu. It is expected to be called on the main goroutine while
// the HTTP server runs in a separate goroutine.
//
// listenAddr is the local address the Client serves on (shown for reference).
func runTray(listenAddr string) {
	onReady := func() {
		systray.SetIcon(trayIcon)
		systray.SetTooltip(fmt.Sprintf("Blendkit-Client v%s — %s", ClientVersion, listenAddr))

		mVersion := systray.AddMenuItem(fmt.Sprintf("Blendkit-Client v%s", ClientVersion), "")
		mVersion.Disable()
		mAddr := systray.AddMenuItem("Listening on "+listenAddr, "Local address the Client serves on")
		mAddr.Disable()
		mNetwork := systray.AddMenuItem("Network issue", "Open Client Status for details")
		mNetwork.Hide()

		systray.AddSeparator()
		mOpenWeb := systray.AddMenuItem("Open Blendkit.com", "Open the Blendkit website in your browser")
		mOpenStatus := systray.AddMenuItem("Open Client Status", "Open Client status, settings and connected software in your browser")
		mOpenDev := systray.AddMenuItem("Open Dev Dashboard", "Open the Client's developer dashboard in your browser")
		// The dev dashboard is only served when BLENDKIT_DEBUG=1; hide the
		// menu entry otherwise so it can't link to a 404.
		if !devDashboardEnabled() {
			mOpenDev.Hide()
		}
		systray.AddSeparator()
		mQuit := systray.AddMenuItem("Quit", "Stop the Blendkit-Client")

		statusURL := fmt.Sprintf("http://%s/", listenAddr)
		devURL := fmt.Sprintf("http://%s/dev", listenAddr)

		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			lastIssue := ""
			for {
				select {
				case <-ticker.C:
					if issue := clientNetworkHealth.get().Issue; issue != lastIssue {
						lastIssue = issue
						if issue == "" {
							mNetwork.Hide()
						} else {
							mNetwork.SetTitle("Network issue: " + issue)
							mNetwork.Show()
						}
					}
				case <-mNetwork.ClickedCh:
					openInBrowser(statusURL + "#code=" + newPageCode())
				case <-mOpenWeb.ClickedCh:
					openInBrowser(getServer())
				case <-mOpenStatus.ClickedCh:
					openInBrowser(statusURL + "#code=" + newPageCode())
				case <-mOpenDev.ClickedCh:
					openInBrowser(devURL + "#code=" + newPageCode())
				case <-mQuit.ClickedCh:
					systray.Quit()
					return
				}
			}
		}()
	}

	onExit := func() {
		BKLog.Printf("%s Tray closed, shutting down.", EmoOK)
		os.Exit(0)
	}

	systray.Run(onReady, onExit)
}

// openInBrowser opens the given URL in the default web browser on Windows, MacOS and Linux.
func openInBrowser(url string) {
	var cmd string
	var args []string
	switch runtime.GOOS {
	case "windows":
		cmd = "rundll32"
		args = []string{"url.dll,FileProtocolHandler", url}
	case "darwin":
		cmd = "open"
		args = []string{url}
	default: // WSL is not a valid use case, so we do not handle it in here
		cmd = "xdg-open"
		args = []string{url}
	}

	err := exec.Command(cmd, args...).Start()
	if err != nil {
		BKLog.Printf("%s Could not open browser for %s: %v", EmoWarning, url, err)
	}
}
