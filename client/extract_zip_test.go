package main

import (
	"archive/zip"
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
