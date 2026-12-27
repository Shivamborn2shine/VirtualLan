package transfer

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"vlan/internal/protocol"
)

// FileEntry describes a single file inside a transfer manifest.
type FileEntry struct {
	Index   int    `json:"index"`
	RelPath string `json:"relPath"`
	Size    int64  `json:"size"`
	IsMicro bool   `json:"isMicro"`
}

// Manifest contains the full file tree metadata exchanged during /p2p/offer.
type Manifest struct {
	TransferID     string      `json:"transferId"`
	SenderID       string      `json:"senderId"`
	SenderName     string      `json:"senderName"`
	SenderDataPort int         `json:"senderDataPort"`
	Title          string      `json:"title"`
	ChunkSizeBytes int64       `json:"chunkSizeBytes"`
	TotalBytes     int64       `json:"totalBytes"`
	TotalFiles     int         `json:"totalFiles"`
	TotalWorkItems uint32      `json:"totalWorkItems"`
	MicroFiles     int         `json:"microFiles"`
	StripedFiles   int         `json:"stripedFiles"`
	ModeLabel      string      `json:"modeLabel"` // Striped Chunks | Micro-Pack Turbo | Hybrid Turbo
	Files          []FileEntry `json:"files"`
	EmptyDirs      []string    `json:"emptyDirs,omitempty"`
}

// WorkItemKind distinguishes striped large-file chunks from packed micro-file bundles.
type WorkItemKind uint8

const (
	WorkChunk WorkItemKind = iota + 1
	WorkMicroPack
)

// WorkItem is an atomic schedulable unit pushed into the multi-lane work-stealing queue.
type WorkItem struct {
	WorkID      uint32
	Kind        WorkItemKind
	FileIndex   int   // used when Kind == WorkChunk
	Offset      int64 // used when Kind == WorkChunk
	Length      int64 // used when Kind == WorkChunk
	FileIndices []int // used when Kind == WorkMicroPack
	TotalBytes  int64 // payload bytes represented by this unit
}

// BuildManifest walks selected OS paths, builds the portable Manifest, and generates WorkItems
// plus a local map of fileIndex -> absolute source path for the sender.
func BuildManifest(paths []string, chunkSizeBytes int64) (*Manifest, []WorkItem, []string, error) {
	if chunkSizeBytes <= 0 {
		chunkSizeBytes = 4 * 1024 * 1024
	}
	if len(paths) == 0 {
		return nil, nil, nil, fmt.Errorf("no files or folders selected")
	}

	var entries []FileEntry
	var srcPaths []string
	var emptyDirs []string
	seenRel := make(map[string]bool)
	seenEmpty := make(map[string]bool)

	addFile := func(absPath, relPath string, size int64) {
		rel := strings.ReplaceAll(relPath, "\\", "/")
		rel = strings.TrimLeft(rel, "/")
		if rel == "" || seenRel[rel] {
			return
		}
		seenRel[rel] = true
		idx := len(entries)
		entries = append(entries, FileEntry{
			Index:   idx,
			RelPath: rel,
			Size:    size,
			IsMicro: size < protocol.MicroFileThresholdBytes,
		})
		srcPaths = append(srcPaths, absPath)
	}

	for _, rawPath := range paths {
		absPath := filepath.Clean(rawPath)
		info, err := os.Stat(absPath)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("stat %s: %w", absPath, err)
		}
		if !info.IsDir() {
			addFile(absPath, filepath.Base(absPath), info.Size())
			continue
		}

		rootName := filepath.Base(absPath)
		if rootName == "." || rootName == string(filepath.Separator) || strings.HasSuffix(rootName, ":") {
			rootName = "Folder"
		}
		parentDir := filepath.Dir(absPath)

		err = filepath.WalkDir(absPath, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			rel, rerr := filepath.Rel(parentDir, p)
			if rerr != nil {
				rel = filepath.Join(rootName, filepath.Base(p))
			}
			relSlash := strings.ReplaceAll(rel, "\\", "/")
			if d.IsDir() {
				children, err := os.ReadDir(p)
				if err == nil && len(children) == 0 && !seenEmpty[relSlash] {
					seenEmpty[relSlash] = true
					emptyDirs = append(emptyDirs, relSlash)
				}
				return nil
			}
			fi, ierr := d.Info()
			if ierr != nil {
				return ierr
			}
			addFile(p, relSlash, fi.Size())
			return nil
		})
		if err != nil {
			return nil, nil, nil, fmt.Errorf("walk %s: %w", absPath, err)
		}
	}

	if len(entries) == 0 && len(emptyDirs) == 0 {
		return nil, nil, nil, fmt.Errorf("selected paths contain no files")
	}

	// Deterministic order for reproducible resume bitmasks.
	// Keep srcPaths synchronized with entries.
	type pair struct {
		entry FileEntry
		src   string
	}
	pairs := make([]pair, len(entries))
	for i := range entries {
		pairs[i] = pair{entry: entries[i], src: srcPaths[i]}
	}
	sort.Slice(pairs, func(i, j int) bool {
		return pairs[i].entry.RelPath < pairs[j].entry.RelPath
	})
	for i := range pairs {
		pairs[i].entry.Index = i
		entries[i] = pairs[i].entry
		srcPaths[i] = pairs[i].src
	}

	var work []WorkItem
	var totalBytes int64
	var microFiles, stripedFiles int
	var nextWorkID uint32

	var currentPack []int
	var currentPackBytes int64

	flushPack := func() {
		if len(currentPack) == 0 {
			return
		}
		packCopy := make([]int, len(currentPack))
		copy(packCopy, currentPack)
		work = append(work, WorkItem{
			WorkID:      nextWorkID,
			Kind:        WorkMicroPack,
			FileIndices: packCopy,
			TotalBytes:  currentPackBytes,
		})
		nextWorkID++
		currentPack = currentPack[:0]
		currentPackBytes = 0
	}

	for _, e := range entries {
		totalBytes += e.Size
		if e.IsMicro {
			microFiles++
			if len(currentPack) > 0 && (currentPackBytes+e.Size > protocol.DefaultMicroPackBytes || len(currentPack) >= protocol.MaxMicroPackFiles) {
				flushPack()
			}
			currentPack = append(currentPack, e.Index)
			currentPackBytes += e.Size
		} else {
			stripedFiles++
			for off := int64(0); off < e.Size; off += chunkSizeBytes {
				length := chunkSizeBytes
				if off+length > e.Size {
					length = e.Size - off
				}
				work = append(work, WorkItem{
					WorkID:     nextWorkID,
					Kind:       WorkChunk,
					FileIndex:  e.Index,
					Offset:     off,
					Length:     length,
					TotalBytes: length,
				})
				nextWorkID++
			}
		}
	}
	flushPack()

	modeLabel := "Hybrid Turbo"
	if stripedFiles > 0 && microFiles == 0 {
		modeLabel = "Striped Chunks"
	} else if microFiles > 0 && stripedFiles == 0 {
		modeLabel = "Micro-Pack Turbo"
	}

	title := ""
	if len(paths) == 1 {
		title = filepath.Base(filepath.Clean(paths[0]))
	} else if len(entries) == 1 {
		title = filepath.Base(entries[0].RelPath)
	} else {
		title = fmt.Sprintf("%d items (%d files)", len(paths), len(entries))
	}

	m := &Manifest{
		Title:          title,
		ChunkSizeBytes: chunkSizeBytes,
		TotalBytes:     totalBytes,
		TotalFiles:     len(entries),
		TotalWorkItems: uint32(len(work)),
		MicroFiles:     microFiles,
		StripedFiles:   stripedFiles,
		ModeLabel:      modeLabel,
		Files:          entries,
		EmptyDirs:      emptyDirs,
	}
	return m, work, srcPaths, nil
}

// BuildWorkItemsFromManifest reconstructs identical WorkItems on the receiver side (used for validation/resumption).
func BuildWorkItemsFromManifest(m *Manifest) []WorkItem {
	chunkSize := m.ChunkSizeBytes
	if chunkSize <= 0 {
		chunkSize = 4 * 1024 * 1024
	}
	var work []WorkItem
	var nextWorkID uint32
	var currentPack []int
	var currentPackBytes int64

	flushPack := func() {
		if len(currentPack) == 0 {
			return
		}
		packCopy := make([]int, len(currentPack))
		copy(packCopy, currentPack)
		work = append(work, WorkItem{
			WorkID:      nextWorkID,
			Kind:        WorkMicroPack,
			FileIndices: packCopy,
			TotalBytes:  currentPackBytes,
		})
		nextWorkID++
		currentPack = currentPack[:0]
		currentPackBytes = 0
	}

	for _, e := range m.Files {
		if e.IsMicro {
			if len(currentPack) > 0 && (currentPackBytes+e.Size > protocol.DefaultMicroPackBytes || len(currentPack) >= protocol.MaxMicroPackFiles) {
				flushPack()
			}
			currentPack = append(currentPack, e.Index)
			currentPackBytes += e.Size
		} else {
			for off := int64(0); off < e.Size; off += chunkSize {
				length := chunkSize
				if off+length > e.Size {
					length = e.Size - off
				}
				work = append(work, WorkItem{
					WorkID:     nextWorkID,
					Kind:       WorkChunk,
					FileIndex:  e.Index,
					Offset:     off,
					Length:     length,
					TotalBytes: length,
				})
				nextWorkID++
			}
		}
	}
	flushPack()
	return work
}

// SanitizeRelPath enforces strict containment within baseDir, rejecting traversal attempts.
func SanitizeRelPath(baseDir, relPath string) (string, error) {
	if relPath == "" {
		return "", fmt.Errorf("empty relative path")
	}
	if strings.ContainsRune(relPath, 0) {
		return "", fmt.Errorf("null byte in path")
	}
	normalized := strings.ReplaceAll(relPath, "\\", "/")
	if strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("absolute path rejected: %s", relPath)
	}
	// Reject Windows drive letter prefixes (e.g., C:foo or C:/foo)
	if len(normalized) >= 2 && normalized[1] == ':' && ((normalized[0] >= 'a' && normalized[0] <= 'z') || (normalized[0] >= 'A' && normalized[0] <= 'Z')) {
		return "", fmt.Errorf("drive-qualified path rejected: %s", relPath)
	}
	parts := strings.Split(normalized, "/")
	for _, p := range parts {
		if p == ".." {
			return "", fmt.Errorf("path traversal rejected: %s", relPath)
		}
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	joined := filepath.Clean(filepath.Join(absBase, filepath.FromSlash(normalized)))
	rel, err := filepath.Rel(absBase, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("resolved path escapes save directory: %s", relPath)
	}
	return joined, nil
}
