package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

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
// (name.ext, name_1.ext, ...) and returns the stored filename.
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
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// cmdImage dispatches `image copy` / `image list`. A leading flag defaults to
// copy (backward compatibility: `image --path PATH --model M`).
func cmdImage(ctx *cliContext, args []string) Outcome {
	if len(args) == 0 {
		out := cmdImageCopy(ctx, args)
		out.Command = "image copy"
		return out
	}
	switch args[0] {
	case "copy":
		out := cmdImageCopy(ctx, args[1:])
		out.Command = "image copy"
		return out
	case "list":
		out := cmdImageList(ctx, args[1:])
		out.Command = "image list"
		return out
	default:
		if strings.HasPrefix(args[0], "-") {
			out := cmdImageCopy(ctx, args)
			out.Command = "image copy"
			return out
		}
		return errOutcome(validationErr(
			fmt.Sprintf("unknown image subcommand: %s (want copy or list)", args[0]),
			"Run 'superdoutor help image' for the image subcommands",
			map[string]interface{}{"subcommands": []string{"copy", "list"}},
		), []NextAction{{Command: "superdoutor image list", Why: "list stored images"}, imageCopyExample()})
	}
}

// cmdImageCopy returns the full copied image (id, path, full_path, model,
// created_at, bytes), flattened and nested under "image".
func cmdImageCopy(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("image copy")
	path := fs.String("path", "", "path to source image (required)")
	var model string
	fs.StringVar(&model, "model", "", "model name used to generate (required)")
	fs.StringVar(&model, "m", "", "model name (alias for --model)")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("image copy", err)
	}
	if o := checkNoArgs("image copy", rest); o != nil {
		return *o
	}
	if *path == "" {
		return errOutcome(validationErr("--path is required", "pass --path <image file>", map[string]interface{}{"flag": "--path"}),
			[]NextAction{imageCopyExample()})
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return errOutcome(validationErr("--model is required (always explicit on image copy)", "pass --model <model>", map[string]interface{}{"flag": "--model"}), guideNext())
	}
	info, err := os.Stat(*path)
	if err != nil {
		return errOutcome(validationErr(fmt.Sprintf("source image not found: %s", *path), "pass --path <existing image file>", map[string]interface{}{"path": *path}), guideNext())
	}
	if info.IsDir() {
		return errOutcome(validationErr(fmt.Sprintf("source image is a directory: %s", *path), "pass --path <image file>, not a directory", map[string]interface{}{"path": *path}), guideNext())
	}
	h, failOpen := ctx.openExistingDB(dbFlag)
	if failOpen != nil {
		return *failOpen
	}
	defer h.Close()
	dir, derr := imageDir(h.path)
	if derr != nil {
		return errOutcome(runtimeErr("io", "failed to resolve image dir: "+derr.Error(), "", map[string]interface{}{"db_path": h.path}, false), guideNext())
	}
	stored, err := copyImageToDir(*path, dir)
	if err != nil {
		return errOutcome(runtimeErr("io", "failed to copy image: "+err.Error(), "check the source path and image dir", map[string]interface{}{"path": *path, "image_dir": dir}, false), statusNext())
	}
	img, err := CreateImage(h.db, stored, model)
	if err != nil {
		_ = os.Remove(filepath.Join(dir, stored))
		return outcomeFromErr(err, statusNext())
	}
	fullPath := filepath.Join(dir, stored)
	var bytes int64
	if fi, serr := os.Stat(fullPath); serr == nil {
		bytes = fi.Size()
	}
	dto := ImageDTOFrom(img)
	dto.FullPath = fullPath
	dto.Bytes = bytes
	return Outcome{
		Data:        imageDataMap(dto, h.path),
		NextActions: []NextAction{createAfterImageCopy(img.ID, model)},
	}
}

// cmdImageList returns the paged image listing.
func cmdImageList(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("image list")
	limit := fs.Int("limit", 50, "max items per page (default 50)")
	offset := fs.Int("offset", 0, "items to skip for paging")
	search := fs.String("search", "", "substring match on stored path or model")
	var model string
	fs.StringVar(&model, "model", "", "filter by stored model")
	fs.StringVar(&model, "m", "", "filter by stored model (alias)")
	var imageID int64
	fs.Int64Var(&imageID, "image-id", 0, "filter by image id")
	fs.Int64Var(&imageID, "imageid", 0, "deprecated alias for --image-id")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("image list", err)
	}
	if o := checkNoArgs("image list", rest); o != nil {
		return *o
	}
	if o := validatePaging("image list", *limit, *offset); o != nil {
		return *o
	}
	if imageID < 0 {
		return errOutcome(validationErr("--image-id must be positive", "pass --image-id <id from 'superdoutor image list'>", nil), guideNext())
	}
	h, failOpen := ctx.openExistingDB(dbFlag)
	if failOpen != nil {
		return *failOpen
	}
	defer h.Close()
	items, total, err := ListImages(h.db, ListOptions{Limit: *limit, Offset: *offset, Search: *search, Model: model, ImageID: imageIDPtr(imageID)})
	if err != nil {
		return outcomeFromErr(err, statusNext())
	}
	data := listImagePage(items, total, *limit, *offset, h.path)
	data["db_path"] = h.path
	hasMore := *offset+len(items) < total
	var actions []NextAction
	switch {
	case hasMore && len(items) > 0:
		actions = []NextAction{{Command: listNextCommand(*limit, *offset+len(items), *search, model, imageID, true), Why: "fetch the next page"}}
	case total == 0:
		actions = []NextAction{imageCopyExample()}
	default:
		actions = []NextAction{imageCopyExample(), {Command: "superdoutor list", Why: "list prompts"}}
	}
	return Outcome{Data: data, NextActions: actions}
}
