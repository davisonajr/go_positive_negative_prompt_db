package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func defaultImageDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".superdoutor", "img"), nil
}

// safeImageName reduces a source path to a bare filename with unsafe
// characters replaced by '_'.
func safeImageName(srcPath string) string {
	name := filepath.Base(srcPath)
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	name = b.String()
	if name == "" || name == "." || name == ".." {
		return "image"
	}
	return name
}

// copyImageToDir copies srcPath into dir under a collision-safe name
// (name.ext, name_1.ext, name_2.ext, ...) and returns the stored filename.
func copyImageToDir(srcPath, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	base := safeImageName(srcPath)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)

	for i := 0; ; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s_%d%s", stem, i, ext)
		}
		dst := filepath.Join(dir, name)
		if _, err := os.Stat(dst); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", err
		}
		if err := copyFile(srcPath, dst); err != nil {
			return "", err
		}
		return name, nil
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

// cmdImage dispatches `image copy` / `image list`. With no subcommand (or a
// leading flag) it defaults to copy, so `image --path PATH` also works.
func cmdImage(args []string) error {
	if len(args) == 0 {
		return cmdImageCopy(args)
	}
	switch args[0] {
	case "copy":
		return cmdImageCopy(args[1:])
	case "list":
		return cmdImageList(args[1:])
	default:
		if strings.HasPrefix(args[0], "-") {
			return cmdImageCopy(args)
		}
		return fmt.Errorf("unknown image subcommand: %s (want copy or list)", args[0])
	}
}

func cmdImageCopy(args []string) error {
	fs := flag.NewFlagSet("image copy", flag.ExitOnError)
	path := fs.String("path", "", "path to source image (required)")
	model := fs.String("model", "user", "model name used to generate")
	dbPath := fs.String("db", "", "database path (default /superdoutor.db)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *path == "" {
		return fmt.Errorf("--path is required")
	}

	info, err := os.Stat(*path)
	if err != nil {
		return fmt.Errorf("cannot stat source image: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("source image is a directory: %s", *path)
	}

	dir, err := defaultImageDir()
	if err != nil {
		return err
	}

	db, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	stored, err := copyImageToDir(*path, dir)
	if err != nil {
		return err
	}

	img, err := CreateImage(db, stored, *model)
	if err != nil {
		_ = os.Remove(filepath.Join(dir, stored))
		return err
	}

	fmt.Printf("image #%d saved as %s\n", img.ID, stored)
	return nil
}

func cmdImageList(args []string) error {
	path, _ := splitDB(args)
	db, err := openDB(path)
	if err != nil {
		return err
	}
	defer db.Close()

	list, err := ListImages(db)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("no images found")
		return nil
	}
	fmt.Printf("%-5s  %-40s  %-20s  %s\n", "ID", "PATH", "MODEL", "CREATED")
	fmt.Println("-----------------------------------------------------------------------------------")
	for _, img := range list {
		fmt.Printf("%-5d  %-40s  %-20s  %s\n", img.ID, truncate(img.Path, 40), truncate(img.Model, 20), img.CreatedAt)
	}
	return nil
}
