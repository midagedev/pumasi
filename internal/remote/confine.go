//go:build darwin || linux

package remote

import (
	"os"
	"path/filepath"
	"strings"
)

// A command is a process of the host's user, but it may write in that user's
// home only to its checkout and to the places toolchains keep their caches:
// `pumasi run -- rm -rf ~` leaves the home as it was. It may still read what
// the user can and write outside the home where the user can.
type confiner struct {
	why  string // why there is none ("" = there is)
	wrap func(repo, slot, run string, more []string) []string
}

func open(why string) confiner {
	return confiner{why: why, wrap: func(string, string, string, []string) []string { return nil }}
}

// caches are the places in a home that toolchains write to, and the tool
// that does. With a tool on PATH its place is made, since on Linux only what
// is there can be let through.
var caches = []struct{ dir, tool string }{
	{".cache", ""}, {".cargo", "cargo"}, {".rustup", "rustup"}, {"go", "go"},
	{".npm", "npm"}, {".local/share/pnpm", "pnpm"}, {".local/state/pnpm", "pnpm"}, {".pnpm-store", ""}, {".yarn", "yarn"}, {".bun", "bun"}, {".deno", ""},
	{".gradle", "java"}, {".m2", "mvn"}, {".ivy2", ""}, {".sbt", ""}, {".nuget", "dotnet"}, {".dotnet", "dotnet"},
	{".nv", "nvidia-smi"}, {".local/share/uv", "uv"}, {".elan", "elan"}, {".swiftpm", "swift"}, {".cocoapods", "pod"}, {".gem", ""}, {".zig-cache", ""},
	{"Library/Caches", ""}, {"Library/pnpm", ""}, {"Library/Developer", ""}, {"Library/Logs", ""}, {"Library/org.swift.swiftpm", ""},
}

// ToolVars are variables that say where a toolchain is, on a machine where it
// is not at its usual place. Those that lead into the home are written to.
var ToolVars = []string{"CARGO_HOME", "RUSTUP_HOME", "GOPATH", "GOROOT", "GOMODCACHE", "GOCACHE", "JAVA_HOME", "GRADLE_USER_HOME", "ANDROID_HOME",
	"ANDROID_SDK_ROOT", "PNPM_HOME", "NVM_DIR", "VOLTA_HOME", "BUN_INSTALL", "PYENV_ROOT", "UV_CACHE_DIR", "PLAYWRIGHT_BROWSERS_PATH",
	"DEVELOPER_DIR", "DOTNET_ROOT", "XDG_CACHE_HOME", "LD_LIBRARY_PATH", "CUDA_HOME"}

// cacheDirs are the caches of hm and the directories the host's own variables name.
func cacheDirs(h *Host, hm string) (out []string) {
	for _, c := range caches {
		out = append(out, filepath.Join(hm, c.dir))
	}
	for _, v := range ToolVars {
		for _, d := range filepath.SplitList(h.Env[v]) {
			if r := real(d); strings.HasPrefix(r, hm+"/") {
				out = append(out, r)
			}
		}
	}
	return out
}

// home is the user's home with links resolved, as the sandboxes compare paths.
func home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return real(h)
}

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func globbed(g string) []string {
	m, _ := filepath.Glob(g)
	return m
}
