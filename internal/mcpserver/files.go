package mcpserver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func defaultFileRoot() string {
	return filepath.Join(os.TempDir(), "handcium-mcp")
}

// ensureFileRoot resolves and validates the configured file root directory,
// creating it on demand with 0o700 permissions if it does not yet exist.
// It returns both the cleaned absolute path and the symlink-resolved canonical path.
func (s *Server) ensureFileRoot() (absRoot, canonRoot string, err error) {
	root := strings.TrimSpace(s.fileRoot)
	if root == "" {
		root = defaultFileRoot()
	}
	absRoot, err = filepath.Abs(root)
	if err != nil {
		return "", "", fmt.Errorf("resolve file root %q: %w", root, err)
	}
	info, err := os.Stat(absRoot)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(absRoot, 0o700); err != nil {
			return "", "", fmt.Errorf("create file root %q: %w", absRoot, err)
		}
	} else if err != nil {
		return "", "", fmt.Errorf("stat file root %q: %w", absRoot, err)
	} else if !info.IsDir() {
		return "", "", fmt.Errorf("file root %q is not a directory", absRoot)
	}
	canonRoot, err = filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", "", fmt.Errorf("canonicalize file root %q: %w", absRoot, err)
	}
	return absRoot, canonRoot, nil
}

// hasDotDotSegment reports whether p contains any ".." path segment.
func hasDotDotSegment(p string) bool {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool {
		return r == '/' || r == filepath.Separator
	}) {
		if seg == ".." {
			return true
		}
	}
	return false
}

// resolveRelativePath normalizes callerPath into a local relative path inside
// the file root, rejecting empty paths, NUL bytes, trailing directory slashes,
// ".." traversal segments, outside absolute paths, and the root directory itself.
func resolveRelativePath(callerPath, absRoot, canonRoot string) (string, error) {
	if strings.TrimSpace(callerPath) == "" {
		return "", errors.New("filePath must not be empty")
	}
	if strings.ContainsRune(callerPath, 0) {
		return "", errors.New("filePath contains NUL byte")
	}
	if strings.HasSuffix(callerPath, "/") || strings.HasSuffix(callerPath, string(filepath.Separator)) {
		return "", fmt.Errorf("filePath %q must name a file, not a directory", callerPath)
	}
	if hasDotDotSegment(callerPath) {
		return "", fmt.Errorf("filePath %q must not contain '..' traversal segments", callerPath)
	}

	var rel string
	if filepath.IsAbs(callerPath) {
		clean := filepath.Clean(callerPath)
		if r, err := filepath.Rel(canonRoot, clean); err == nil && filepath.IsLocal(r) {
			rel = r
		} else if absRoot != canonRoot {
			if r, err := filepath.Rel(absRoot, clean); err == nil && filepath.IsLocal(r) {
				rel = r
			}
		}
		if rel == "" {
			return "", fmt.Errorf("filePath %q is outside allowed file root %q", callerPath, canonRoot)
		}
	} else {
		clean := filepath.Clean(callerPath)
		if !filepath.IsLocal(clean) {
			return "", fmt.Errorf("filePath %q escapes allowed file root %q", callerPath, canonRoot)
		}
		rel = clean
	}

	if rel == "." || rel == "" {
		return "", fmt.Errorf("filePath %q must point to a file inside %q, not the root directory", callerPath, canonRoot)
	}
	return rel, nil
}

// writeConfinedFile writes data to callerPath strictly inside the server's fileRoot
// using os.OpenRoot with O_WRONLY|O_CREATE|O_EXCL and mode 0o600 to prevent
// symlink escapes and overwriting existing files.
func (s *Server) writeConfinedFile(callerPath string, data []byte) (string, error) {
	absRoot, canonRoot, err := s.ensureFileRoot()
	if err != nil {
		return "", err
	}
	rel, err := resolveRelativePath(callerPath, absRoot, canonRoot)
	if err != nil {
		return "", err
	}

	root, err := os.OpenRoot(canonRoot)
	if err != nil {
		return "", fmt.Errorf("open file root %q: %w", canonRoot, err)
	}
	defer root.Close()

	if dir := filepath.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("create parent directory for %q: %w", callerPath, err)
		}
	}

	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("refusing to overwrite existing file %q: %w", filepath.Join(canonRoot, rel), err)
		}
		return "", fmt.Errorf("open %q for writing inside %q: %w", callerPath, canonRoot, err)
	}

	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		_ = root.Remove(rel)
		return "", fmt.Errorf("write %q: %w", callerPath, writeErr)
	}
	if closeErr != nil {
		_ = root.Remove(rel)
		return "", fmt.Errorf("close %q: %w", callerPath, closeErr)
	}

	return filepath.Join(canonRoot, rel), nil
}

// resolveUploadFile validates that callerPath resolves (after symlink resolution)
// to an existing regular file strictly inside the server's fileRoot, and returns
// its canonical path.
func (s *Server) resolveUploadFile(callerPath string) (string, error) {
	absRoot, canonRoot, err := s.ensureFileRoot()
	if err != nil {
		return "", err
	}
	rel, err := resolveRelativePath(callerPath, absRoot, canonRoot)
	if err != nil {
		return "", err
	}

	candidate := filepath.Join(canonRoot, rel)
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("file not found: %s", callerPath)
		}
		return "", fmt.Errorf("resolve upload file %q: %w", callerPath, err)
	}

	resolvedRel, err := filepath.Rel(canonRoot, resolved)
	if err != nil || !filepath.IsLocal(resolvedRel) || resolvedRel == "." {
		return "", fmt.Errorf("upload path %q resolves outside allowed file root %q", callerPath, canonRoot)
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("file not found: %s", callerPath)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("upload path %q is not a regular file", callerPath)
	}

	return resolved, nil
}
