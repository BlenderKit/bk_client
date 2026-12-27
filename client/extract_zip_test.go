package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeTestZip(t *testing.T, dir string, headers ...*zip.FileHeader) string {
	t.Helper()
	zipPath := filepath.Join(dir, "asset.zip")
	file, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writer := zip.NewWriter(file)
	for _, header := range headers {
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte("content")); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return zipPath
}

func TestExtractZipKeepsEntriesInTargetDir(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "a", "b")
	zipPath := writeTestZip(t, root,
		&zip.FileHeader{Name: "model.blend"},
		&zip.FileHeader{Name: "textures/wood.png"},
		&zip.FileHeader{Name: "textures/../normal.png"},
	)

	if err := extractZip(zipPath, targetDir); err != nil {
		t.Fatalf("extractZip() error = %v", err)
	}
	for _, name := range []string{"model.blend", "textures/wood.png", "normal.png"} {
		if _, err := os.Stat(filepath.Join(targetDir, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s not extracted: %v", name, err)
		}
	}
}

func TestExtractZipRefusesEntriesOutsideTargetDir(t *testing.T) {
	names := []string{
		"../outside.txt",
		"textures/../../outside.txt",
		"/outside.txt",
		`..\outside.txt`,
		`textures\..\..\outside.txt`,
		`\outside.txt`,
	}
	if runtime.GOOS == "windows" {
		names = append(names, `C:\outside.txt`, `C:outside.txt`)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			targetDir := filepath.Join(root, "a", "b")
			zipPath := writeTestZip(t, root, &zip.FileHeader{Name: "model.blend"}, &zip.FileHeader{Name: name})

			if err := extractZip(zipPath, targetDir); err == nil {
				t.Fatalf("extractZip() accepted entry %q", name)
			}
			if _, err := os.Stat(filepath.Join(targetDir, "model.blend")); err == nil {
				t.Errorf("extractZip() unpacked the archive before refusing entry %q", name)
			}
			for _, outside := range []string{filepath.Join(root, "a", "outside.txt"), filepath.Join(root, "outside.txt")} {
				if _, err := os.Stat(outside); err == nil {
					t.Errorf("entry %q was written to %s", name, outside)
				}
			}
		})
	}
}

func TestExtractZipRefusesSymlinkEntries(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	link := &zip.FileHeader{Name: "textures"}
	link.SetMode(os.ModeSymlink | 0o777)
	zipPath := writeTestZip(t, root, link)

	if err := extractZip(zipPath, targetDir); err == nil {
		t.Fatal("extractZip() accepted a symlink entry")
	}
}

func setZipLimits(t *testing.T, maxBytes int64, maxEntries int) {
	t.Helper()
	oldBytes, oldEntries := maxZipExtractBytes, maxZipEntries
	maxZipExtractBytes, maxZipEntries = maxBytes, maxEntries
	t.Cleanup(func() { maxZipExtractBytes, maxZipEntries = oldBytes, oldEntries })
}

func TestExtractZipStopsAtSizeLimit(t *testing.T) {
	setZipLimits(t, 64<<10, maxZipEntries)
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	zipPath := filepath.Join(root, "asset.zip")
	// 4 MiB of zeros compress to a few KiB.
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	entry, err := writer.CreateHeader(&zip.FileHeader{Name: "model.blend", Method: zip.Deflate})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(make([]byte, 4<<20)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := extractZip(zipPath, targetDir); err == nil {
		t.Fatal("extractZip() unpacked more than the size limit")
	}
	if info, err := os.Stat(filepath.Join(targetDir, "model.blend")); err == nil && info.Size() > maxZipExtractBytes+1 {
		t.Errorf("extractZip() wrote %d bytes, limit is %d", info.Size(), maxZipExtractBytes)
	}
}

func TestExtractZipSizeLimitCountsAllEntries(t *testing.T) {
	// Each entry holds 7 bytes ("content"); three fit, the fourth goes over.
	setZipLimits(t, 21, maxZipEntries)
	root := t.TempDir()
	headers := []*zip.FileHeader{}
	for i := range 4 {
		headers = append(headers, &zip.FileHeader{Name: fmt.Sprintf("file%d.txt", i)})
	}
	zipPath := writeTestZip(t, root, headers...)

	if err := extractZip(zipPath, filepath.Join(root, "full")); err == nil {
		t.Fatal("extractZip() unpacked more than the size limit")
	}
	if err := extractZip(writeTestZip(t, t.TempDir(), headers[:3]...), filepath.Join(root, "fits")); err != nil {
		t.Fatalf("extractZip() refused an archive within the size limit: %v", err)
	}
}

func TestExtractZipRefusesTooManyEntries(t *testing.T) {
	setZipLimits(t, maxZipExtractBytes, 3)
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	zipPath := writeTestZip(t, root,
		&zip.FileHeader{Name: "model.blend"},
		&zip.FileHeader{Name: "a.png"},
		&zip.FileHeader{Name: "b.png"},
		&zip.FileHeader{Name: "c.png"},
	)

	if err := extractZip(zipPath, targetDir); err == nil {
		t.Fatal("extractZip() accepted more entries than the limit")
	}
	if _, err := os.Stat(filepath.Join(targetDir, "model.blend")); err == nil {
		t.Error("extractZip() unpacked the archive before refusing it")
	}
}
