package codexapp

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Verification turns run OUTSIDE the delivery worktree. workspaceWrite also
// grants the turn cwd, so merely changing writableRoots with the old cwd would
// accidentally make the delivery source writable again.
func (r *AppServer) verificationWorkspace(input ExecuteRequest, source string) (string, error) {
	parent := filepath.Join(r.config.DataRoot, "codex-verification", input.TenantID, input.RunID)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	root, err := os.MkdirTemp(parent, "verification-")
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	for _, name := range []string{"tmp", "cache", "npm-cache"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
			return "", err
		}
	}
	project := filepath.Join(root, "source")
	err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		name := entry.Name()
		if rel != "." && (name == ".git" || name == ".next" || name == "node_modules" || name == ".codex" || name == ".aws" || name == "coverage" || filepath.ToSlash(rel) == "orbit-runtime/data") {
			// Dependencies remain read-only through the original workspace;
			// avoid copying hundreds of megabytes and any generated build state.
			if name == "node_modules" {
				if err := os.Symlink(path, filepath.Join(project, rel)); err != nil {
					return err
				}
			}
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".env") && name != ".env.example" {
			return nil
		}
		destination := filepath.Join(project, rel)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0o700)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			// Do not follow arbitrary links into host files or credentials.
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if err != nil {
		return "", fmt.Errorf("prepare verification copy: %w", err)
	}
	return root, nil
}

func verificationPolicy(root string) map[string]any {
	return map[string]any{"type": "workspaceWrite", "writableRoots": []string{root}, "networkAccess": false, "excludeSlashTmp": true, "excludeTmpdirEnvVar": true}
}

func verificationEnvironment(env []string, root string) []string {
	replacements := map[string]string{"TMPDIR": filepath.Join(root, "tmp"), "TMP": filepath.Join(root, "tmp"), "TEMP": filepath.Join(root, "tmp"), "XDG_CACHE_HOME": filepath.Join(root, "cache"), "npm_config_cache": filepath.Join(root, "npm-cache"), "NEXT_TELEMETRY_DISABLED": "1", "ORBIT_VERIFICATION_ROOT": root}
	clean := make([]string, 0, len(env)+len(replacements))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := replacements[key]; !replaced {
			clean = append(clean, entry)
		}
	}
	for key, value := range replacements {
		clean = append(clean, key+"="+value)
	}
	return clean
}
