package incremental

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// localReplaceFiles returns the sorted list of .go files under all local
// `replace` targets declared in go.mod, plus a cheap fingerprint of the set
// (count, total size, max mtime). No file contents are read.
func localReplaceFiles(root string) (files []string, fingerprint string, err error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, "", nil
	}
	inBlock := false
	for _, line := range strings.Split(string(data), "\n") {
		// Strip // comments so commented-out replaces are not mistaken for
		// real directives. (Module paths never contain "//".)
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Enter/leave a `replace ( ... )` block.
		if line == "replace (" || line == "replace(" {
			inBlock = true
			continue
		}
		if inBlock && line == ")" {
			inBlock = false
			continue
		}
		if !inBlock && !strings.HasPrefix(line, "replace ") {
			continue
		}
		if inBlock && strings.HasPrefix(line, "replace ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "replace "))
		}
		// Split only on the first =>; a quoted path may legally contain one.
		parts := strings.SplitN(line, "=>", 2)
		if len(parts) != 2 {
			continue
		}
		rhs := strings.Fields(strings.TrimSpace(parts[1]))
		if len(rhs) == 0 {
			continue
		}
		target := strings.Trim(rhs[0], `"`)
		if !strings.HasPrefix(target, ".") && !filepath.IsAbs(target) {
			continue // versioned module from the cache: covered by go.sum
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(root, target)
		}
		walkErr := filepath.Walk(target, func(path string, info os.FileInfo, e error) error {
			if e != nil {
				return nil
			}
			if info.IsDir() {
				base := filepath.Base(path)
				if base == ".git" || base == "vendor" || base == "testdata" || strings.HasPrefix(base, "_") {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) == ".go" {
				files = append(files, path)
			}
			return nil
		})
		if walkErr != nil {
			return nil, "", walkErr
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, "", nil
	}
	// Cheap fingerprint: file count, total size, max mtime. stat(2) on each
	// file is far cheaper than reading every file's contents.
	var count int64
	var totalSize, maxMtime int64
	for _, f := range files {
		info, statErr := os.Stat(f)
		if statErr != nil {
			return nil, "", statErr
		}
		count++
		totalSize += info.Size()
		if m := info.ModTime().UnixNano(); m > maxMtime {
			maxMtime = m
		}
	}
	return files, fmt.Sprintf("%d/%d/%d", count, totalSize, maxMtime), nil
}

// localReplaceHash computes the content hash of all local `replace` target
// sources. Dependencies indexed from a local replace live outside the
// workspace (see isOutOfWorkspace), so the Detector's file Walk never sees
// their edits. Folding their content into a manifest hash makes an edit to a
// replaced module trigger a full rebuild.
func localReplaceHash(root string) (string, error) {
	files, _, err := localReplaceFiles(root)
	if err != nil || len(files) == 0 {
		return "", err
	}
	h := sha256.New()
	for _, f := range files {
		b, readErr := os.ReadFile(f)
		if readErr != nil {
			return "", readErr
		}
		_, _ = h.Write([]byte(f))
		_, _ = h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// localReplaceHashCached avoids re-reading local replace sources when their
// cheap fingerprint is unchanged. The fingerprint and hash are stored in
// metadata alongside the manifest hashes.
func localReplaceHashCached(root string, getMeta func(string) (string, error)) (string, string, error) {
	files, fp, err := localReplaceFiles(root)
	if err != nil || len(files) == 0 {
		return "", "", err
	}
	storedFP, err := getMeta("manifest_local_replaces_fp")
	if err != nil {
		return "", "", err
	}
	storedHash, err := getMeta("manifest_local_replaces")
	if err != nil {
		return "", "", err
	}
	if storedFP == fp && storedHash != "" {
		return storedHash, fp, nil
	}
	h := sha256.New()
	for _, f := range files {
		b, readErr := os.ReadFile(f)
		if readErr != nil {
			return "", "", readErr
		}
		_, _ = h.Write([]byte(f))
		_, _ = h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), fp, nil
}
