package main

import (
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func compressible(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".js", ".mjs", ".css", ".json", ".xml", ".txt", ".svg":
		return true
	}
	return false
}
func precompress(roots []string) error {
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() || !compressible(p) {
				return nil
			}
			st, err := d.Info()
			if err != nil || st.Size() < 1024 {
				return err
			}
			src, err := os.Open(p)
			if err != nil {
				return err
			}
			defer src.Close()
			out, err := os.OpenFile(p+".gz", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
			if errors.Is(err, os.ErrExist) {
				return nil
			}
			if err != nil {
				return err
			}
			z, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
			_, e := io.Copy(z, src)
			return errors.Join(e, z.Close(), out.Close())
		})
		if err != nil {
			return err
		}
	}
	return nil
}
