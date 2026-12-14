package tray

import (
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf16"
)

// A WinForms dialog run by PowerShell, which every Windows has. The texts go
// in through env vars, so nothing in them is ever parsed as script.
const promptScript = `
[Console]::OutputEncoding = [Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
[Windows.Forms.Application]::EnableVisualStyles()
$f = New-Object Windows.Forms.Form
$f.Text = $env:SS_TITLE
$f.FormBorderStyle = 'FixedDialog'
$f.MaximizeBox = $false
$f.MinimizeBox = $false
$f.ShowInTaskbar = $true
$f.TopMost = $true
$f.StartPosition = 'CenterScreen'
$f.AutoScaleMode = 'Dpi'
$f.ClientSize = New-Object Drawing.Size(440, 150)
$l = New-Object Windows.Forms.Label
$l.Text = $env:SS_LABEL
$l.SetBounds(12, 10, 416, 36)
$t = New-Object Windows.Forms.TextBox
$t.Text = $env:SS_VALUE
$t.SetBounds(12, 50, 416, 24)
$e = New-Object Windows.Forms.Label
$e.Text = $env:SS_ERROR
$e.ForeColor = [Drawing.Color]::Firebrick
$e.SetBounds(12, 80, 416, 20)
$ok = New-Object Windows.Forms.Button
$ok.Text = 'Salvar'
$ok.DialogResult = 'OK'
$ok.SetBounds(262, 110, 80, 28)
$no = New-Object Windows.Forms.Button
$no.Text = 'Cancelar'
$no.DialogResult = 'Cancel'
$no.SetBounds(348, 110, 80, 28)
$f.AcceptButton = $ok
$f.CancelButton = $no
$f.Controls.AddRange(@($l, $t, $e, $ok, $no))
$f.Add_Shown({ $f.Activate(); $t.Focus(); $t.SelectAll() })
if ($f.ShowDialog() -eq 'OK') { [Console]::Out.Write('OK:' + $t.Text) }
`

// PromptText shows a one-line text dialog and blocks until it closes. ok is
// false when the user cancels (or the dialog can't open).
func PromptText(title, label, value, errText string) (text string, ok bool) {
	u := utf16.Encode([]rune(promptScript))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.Env = append(os.Environ(), "SS_TITLE="+title, "SS_LABEL="+label, "SS_VALUE="+value, "SS_ERROR="+errText)
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	s := strings.TrimPrefix(string(out), "\xef\xbb\xbf") // UTF-8 BOM
	if !strings.HasPrefix(s, "OK:") {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(s, "OK:")), true
}
