//go:build !windows

package tray

import "log"

// PromptText has no dialog outside Windows yet: edit screenshare.json.
func PromptText(title, label, value, errText string) (string, bool) {
	log.Printf("tray: no text dialog on this system; edit screenshare.json")
	return "", false
}
