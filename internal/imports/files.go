package imports

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var formatByExt = map[string]string{
	".stl": "stl", ".3mf": "3mf", ".obj": "obj", ".ply": "ply", ".glb": "glb", ".gltf": "gltf",
	".gcode": "gcode", ".gco": "gcode", ".g": "gcode",
	".step": "step", ".stp": "step",
}

var imageExt = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true}
var attachmentExt = map[string]bool{".pdf": true, ".txt": true, ".md": true, ".zip": true}

func FormatForName(name string) (string, bool) {
	f, ok := formatByExt[strings.ToLower(filepath.Ext(name))]
	return f, ok
}

func FileKind(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if _, ok := formatByExt[ext]; ok {
		return "model"
	}
	if imageExt[ext] {
		return "image"
	}
	if attachmentExt[ext] {
		return "attachment"
	}
	return ""
}

// SanitizeFilename mirrors the upload handler's filename cleanup.
func SanitizeFilename(s string) string {
	s = strings.ReplaceAll(s, "\\", "/")
	s = filepath.Base(s)
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	if len(s) > 200 {
		s = s[len(s)-200:]
	}
	if s == "." || s == "/" {
		return ""
	}
	return s
}

// EnsureExtension gives a remote file a usable extension when the provider
// only supplies a bare name.
func EnsureExtension(name, contentType string) string {
	name = SanitizeFilename(name)
	if name == "" {
		name = "imported-file"
	}
	if filepath.Ext(name) != "" {
		return name
	}
	switch {
	case strings.Contains(contentType, "image/jpeg"):
		return name + ".jpg"
	case strings.Contains(contentType, "image/png"):
		return name + ".png"
	case strings.Contains(contentType, "image/webp"):
		return name + ".webp"
	case strings.Contains(contentType, "application/pdf"):
		return name + ".pdf"
	case strings.Contains(contentType, "application/zip"):
		return name + ".zip"
	default:
		return name
	}
}

// ValidateModelFile mirrors the upload validation for imported files.
func ValidateModelFile(path, format string) error {
	info, err := os.Stat(path)
	if err != nil {
		return errors.New("file not readable")
	}
	if info.Size() == 0 {
		return errors.New("file is empty")
	}
	switch format {
	case "3mf":
		zr, err := zip.OpenReader(path)
		if err != nil {
			return errors.New("3MF file is not a valid ZIP archive")
		}
		defer zr.Close()
		if len(zr.File) > 10000 {
			return errors.New("3MF archive has too many entries")
		}
		var hasModel bool
		for _, f := range zr.File {
			name := strings.ToLower(f.Name)
			if strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
				return errors.New("3MF archive contains an unsafe path")
			}
			if name == "3d/3dmodel.model" {
				hasModel = true
			}
			if f.UncompressedSize64 > 2<<30 {
				return errors.New("3MF archive expands beyond the size limit")
			}
		}
		if !hasModel {
			return errors.New("3MF archive is missing 3D/3dmodel.model")
		}
	case "gltf":
		b, err := os.ReadFile(path)
		if err != nil || len(b) > 16<<20 {
			return errors.New("GLTF file is too large or unreadable")
		}
		var doc struct {
			Buffers []struct {
				URI string `json:"uri"`
			} `json:"buffers"`
			Images []struct {
				URI string `json:"uri"`
			} `json:"images"`
		}
		if err := json.Unmarshal(b, &doc); err != nil {
			return errors.New("GLTF file is not valid JSON")
		}
		for _, x := range append(doc.Buffers, doc.Images...) {
			if x.URI != "" && !strings.HasPrefix(x.URI, "data:") {
				return errors.New("GLTF with external resources is not supported")
			}
		}
	case "glb":
		f, err := os.Open(path)
		if err != nil {
			return errors.New("GLB file is unreadable")
		}
		defer f.Close()
		var magic [4]byte
		_, _ = io.ReadFull(f, magic[:])
		if string(magic[:]) != "glTF" {
			return errors.New("GLB file has an invalid header")
		}
	case "ply":
		f, err := os.Open(path)
		if err != nil {
			return errors.New("PLY file is unreadable")
		}
		defer f.Close()
		buf := make([]byte, 3)
		_, _ = io.ReadFull(f, buf)
		if !bytes.Equal(buf, []byte("ply")) {
			return errors.New("PLY file has an invalid header")
		}
	case "step":
		f, err := os.Open(path)
		if err != nil {
			return errors.New("STEP file is unreadable")
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err != nil || len(b) == 0 {
			return errors.New("STEP file is empty or unreadable")
		}
		if !bytes.Contains(b, []byte("ISO-10303-21;")) {
			return errors.New("STEP file has an invalid header")
		}
	case "gcode":
		f, err := os.Open(path)
		if err != nil {
			return errors.New("the G-code file is unreadable")
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 2<<20))
		if err != nil || len(b) == 0 {
			return errors.New("the G-code file is empty or unreadable")
		}
		if bytes.IndexByte(b, 0) >= 0 {
			return errors.New("the G-code file appears to be binary")
		}
	case "stl", "obj":
	}
	return nil
}

// ExtractArchive extracts model/image/attachment entries from a ZIP bundle.
// It returns the extracted paths; the caller owns them.
func ExtractArchive(zipPath, destDir string, maxBytes int64, maxFiles int) ([]string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("not a valid ZIP archive")
	}
	defer zr.Close()
	if err := os.MkdirAll(destDir, 0o750); err != nil {
		return nil, err
	}
	var out []string
	var total int64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ToLower(f.Name)
		if strings.Contains(name, "..") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "__macosx") {
			return nil, errors.New("archive contains an unsafe path")
		}
		if FileKind(f.Name) == "" {
			continue
		}
		if len(out) >= maxFiles {
			return nil, errors.New("archive contains too many files")
		}
		if f.UncompressedSize64 > uint64(maxBytes) {
			return nil, errors.New("archive expands beyond the size limit")
		}
		total += int64(f.UncompressedSize64)
		if total > maxBytes {
			return nil, errors.New("archive expands beyond the size limit")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		base := SanitizeFilename(filepath.Base(f.Name))
		dest := filepath.Join(destDir, fmt.Sprintf("%d-%s", len(out), base))
		w, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			rc.Close()
			return nil, err
		}
		n, copyErr := io.Copy(w, io.LimitReader(rc, maxBytes+1))
		closeErr := w.Close()
		rc.Close()
		if copyErr != nil || closeErr != nil || n > maxBytes {
			os.Remove(dest)
			if copyErr != nil {
				return nil, copyErr
			}
			if closeErr != nil {
				return nil, closeErr
			}
			return nil, errors.New("archive entry exceeds the size limit")
		}
		out = append(out, dest)
	}
	return out, nil
}
