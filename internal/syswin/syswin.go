package syswin

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// DirEntry represents a single file or directory inside a local listing.
type DirEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime"`
}

// Shortcut represents a quick-access Windows folder or drive.
type Shortcut struct {
	Label string `json:"label"`
	Path  string `json:"path"`
	Kind  string `json:"kind"` // drive | folder
}

// DirListing is returned by ListDirectory.
type DirListing struct {
	Path      string     `json:"path"`
	Parent    string     `json:"parent"`
	Shortcuts []Shortcut `json:"shortcuts,omitempty"`
	Entries   []DirEntry `json:"entries"`
}

// PickFiles opens a native Windows OpenFileDialog (multi-select) in front of the browser.
func PickFiles() ([]string, error) {
	if runtime.GOOS != "windows" {
		return nil, fmt.Errorf("native file picker is only supported on Windows")
	}
	script := `
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form
$owner.TopMost = $true
$owner.StartPosition = 'Manual'
$owner.Location = New-Object System.Drawing.Point(-32000, -32000)
$owner.Show()
$owner.Activate()
$dlg = New-Object System.Windows.Forms.OpenFileDialog
$dlg.Multiselect = $true
$dlg.Title = 'Select files for VLan HyperBeam transfer'
$dlg.Filter = 'All files (*.*)|*.*'
$res = $dlg.ShowDialog($owner)
$owner.Close()
$owner.Dispose()
if ($res -eq [System.Windows.Forms.DialogResult]::OK) {
    foreach ($f in $dlg.FileNames) {
        [Console]::Out.WriteLine($f)
    }
}
`
	out, err := runPowerShellSTA(script, 5*time.Minute)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		p := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if p != "" {
			paths = append(paths, filepath.Clean(p))
		}
	}
	return paths, nil
}

// PickFolder opens a native Windows FolderBrowserDialog in front of the browser.
func PickFolder() (string, error) {
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("native folder picker is only supported on Windows")
	}
	script := `
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form
$owner.TopMost = $true
$owner.StartPosition = 'Manual'
$owner.Location = New-Object System.Drawing.Point(-32000, -32000)
$owner.Show()
$owner.Activate()
$dlg = New-Object System.Windows.Forms.FolderBrowserDialog
$dlg.Description = 'Select a folder for VLan HyperBeam transfer'
$dlg.ShowNewFolderButton = $true
$res = $dlg.ShowDialog($owner)
$owner.Close()
$owner.Dispose()
if ($res -eq [System.Windows.Forms.DialogResult]::OK -and $dlg.SelectedPath) {
    [Console]::Out.WriteLine($dlg.SelectedPath)
}
`
	out, err := runPowerShellSTA(script, 5*time.Minute)
	if err != nil {
		return "", err
	}
	p := strings.TrimSpace(strings.TrimPrefix(out, "\ufeff"))
	if p == "" {
		return "", nil
	}
	return filepath.Clean(p), nil
}

func runPowerShellSTA(script string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return "", fmt.Errorf("powershell dialog: %s", errMsg)
		}
		return "", err
	}
	return stdout.String(), nil
}

// OpenInExplorer reveals a file or opens a folder in Windows Explorer.
func OpenInExplorer(targetPath string) error {
	if targetPath == "" {
		return fmt.Errorf("empty path")
	}
	cleaned := filepath.Clean(targetPath)
	info, err := os.Stat(cleaned)
	if err != nil {
		// If file missing, fall back to parent dir if it exists
		parent := filepath.Dir(cleaned)
		if _, perr := os.Stat(parent); perr == nil {
			cleaned = parent
			info, _ = os.Stat(cleaned)
		} else {
			return err
		}
	}
	if info != nil && !info.IsDir() {
		return exec.Command("explorer.exe", `/select,`+cleaned).Start()
	}
	return exec.Command("explorer.exe", cleaned).Start()
}

// OpenBrowser opens url in the default Windows browser.
func OpenBrowser(url string) {
	if runtime.GOOS == "windows" {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	}
}

// CheckFirewallRules reports whether the "VLan HyperBeam" inbound firewall rule exists.
func CheckFirewallRules() bool {
	if runtime.GOOS != "windows" {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "netsh", "advfirewall", "firewall", "show", "rule", `name=VLan HyperBeam`)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return false
	}
	txt := out.String()
	return strings.Contains(txt, "VLan HyperBeam") && strings.Contains(strings.ToLower(txt), "yes")
}

// ListDirectory lists drives/shortcuts (when path == "") or entries inside a local directory.
func ListDirectory(path string) (*DirListing, error) {
	shortcuts := listShortcuts()
	if strings.TrimSpace(path) == "" {
		var entries []DirEntry
		for _, sc := range shortcuts {
			if sc.Kind == "drive" {
				entries = append(entries, DirEntry{
					Name:  sc.Label,
					Path:  sc.Path,
					IsDir: true,
				})
			}
		}
		return &DirListing{
			Path:      "",
			Parent:    "",
			Shortcuts: shortcuts,
			Entries:   entries,
		}, nil
	}

	cleaned := filepath.Clean(path)
	dirEntries, err := os.ReadDir(cleaned)
	if err != nil {
		return nil, err
	}

	var entries []DirEntry
	for _, de := range dirEntries {
		info, ierr := de.Info()
		size := int64(0)
		modTime := ""
		if ierr == nil {
			size = info.Size()
			modTime = info.ModTime().Format(time.RFC3339)
		}
		entries = append(entries, DirEntry{
			Name:    de.Name(),
			Path:    filepath.Join(cleaned, de.Name()),
			IsDir:   de.IsDir(),
			Size:    size,
			ModTime: modTime,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := filepath.Dir(cleaned)
	if parent == cleaned {
		parent = ""
	}

	return &DirListing{
		Path:      cleaned,
		Parent:    parent,
		Shortcuts: shortcuts,
		Entries:   entries,
	}, nil
}

func listShortcuts() []Shortcut {
	var out []Shortcut
	if home, err := os.UserHomeDir(); err == nil {
		candidates := []struct {
			label string
			path  string
		}{
			{"Desktop", filepath.Join(home, "Desktop")},
			{"Downloads", filepath.Join(home, "Downloads")},
			{"Documents", filepath.Join(home, "Documents")},
			{"User Home", home},
		}
		for _, c := range candidates {
			if st, err := os.Stat(c.path); err == nil && st.IsDir() {
				out = append(out, Shortcut{Label: c.label, Path: c.path, Kind: "folder"})
			}
		}
	}
	if runtime.GOOS == "windows" {
		for ch := 'A'; ch <= 'Z'; ch++ {
			root := fmt.Sprintf("%c:\\", ch)
			if _, err := os.Stat(root); err == nil {
				out = append(out, Shortcut{Label: fmt.Sprintf("Drive (%c:)", ch), Path: root, Kind: "drive"})
			}
		}
	} else {
		out = append(out, Shortcut{Label: "Root (/)", Path: "/", Kind: "drive"})
	}
	return out
}
