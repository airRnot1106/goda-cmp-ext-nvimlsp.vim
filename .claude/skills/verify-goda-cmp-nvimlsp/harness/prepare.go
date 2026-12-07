package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// repin is what to do when the pinned UI does not fit the versions under test.
const repin = `
Put a goda-cmp-ui-pum.vim that fits them (version and go.sum line) and its pum.vim (nix flake prefetch
github:Shougo/pum.vim/<rev>) in harness/assets/pins.json, then run verify and verify --faults.`

const (
	productModule = "github.com/airRnot1106/goda-cmp-ext-nvimlsp.vim"
	cmpModule     = "github.com/Shougo/goda-cmp.vim"
	godaModule    = "github.com/Shougo/goda.vim"
)

// built is what the journeys run: a plugin binary and the runtime directories.
type built struct {
	dir        string // everything of this run, removed at the end
	nvim, bin  string
	rtp        []string
	ui         string // the one of rtp that is the UI
	vimruntime string // set when a fault changed it
}

func (b *built) close() { os.RemoveAll(b.dir) }

func (b *built) asset(name string) string { return filepath.Join(b.dir, "assets", name) }

// clean takes out what differs between runs.
func (b *built) clean(s string) string {
	for i, d := range b.rtp {
		s = strings.ReplaceAll(s, d, fmt.Sprintf("<rtp%d>", i))
	}
	return strings.ReplaceAll(s, b.dir, "<run>")
}

type pins struct {
	UI struct {
		Module, Version string
		Sums            []string
	}
	Pum struct{ Owner, Repo, Rev, NarHash string }
}

func run1(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s%s", name, strings.Join(args, " "), err, out, stderr.String())
	}
	return strings.TrimSpace(string(out)), nil
}

func moduleVersions(dir string, args ...string) (map[string]string, error) {
	out, err := run1(dir, "go", append(append([]string{"list"}, args...), "-m", "-f", "{{.Path}} {{.Version}}", "all")...)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for l := range strings.Lines(out) {
		if path, version, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			m[path] = version
		}
	}
	return m, nil
}

// prepare builds the plugin binary from the product's code and go.mod, with
// the pinned UI, in a throwaway module. Its errors are regressions only when
// the product or a README-like configuration does not compile.
func prepare(product, out string, f *fault) (b *built, err error) {
	var pin pins
	if err := json.Unmarshal([]byte(asset("pins.json")), &pin); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "verify-nvimlsp-")
	if err != nil {
		return nil, err
	}
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return nil, err
	}
	b = &built{dir: tmp}
	defer func() {
		if err != nil {
			b.close()
			b = nil
		}
	}()
	if err := os.CopyFS(b.dir, assets); err != nil {
		return b, err
	}

	// The tools must be the ones flake.lock pins.
	for _, tool := range []string{"go", "nvim"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			return b, err
		}
		if !strings.HasPrefix(p, "/nix/store/") {
			return b, fmt.Errorf("%s is %s, not the one of flake.lock", tool, p)
		}
		if tool == "nvim" {
			b.nvim = p
		}
	}
	nvimVersion, err := run1("", b.nvim, "--version")
	if err != nil {
		return b, err
	}
	goVersion, err := run1("", "go", "version")
	if err != nil {
		return b, err
	}

	// The product with its own go.mod.
	if _, err := run1(product, "go", "mod", "download"); err != nil {
		return b, err
	}
	want, err := moduleVersions(product)
	if err != nil {
		return b, err
	}
	// The user's module would not inherit a replace directive.
	replaced, err := run1(product, "go", "list", "-m", "-f", "{{if .Replace}}{{.Path}}{{end}}", "all")
	if err != nil {
		return b, err
	}
	if replaced != "" {
		return b, fmt.Errorf("go.mod replaces %s, which users do not get", strings.Join(strings.Fields(replaced), " "))
	}
	if _, err := run1(product, "go", "build", "./..."); err != nil {
		return b, regression{fmt.Errorf("the product does not compile: %w", err)}
	}

	// The user's configuration module: the product, the UI, and the versions of go.mod.
	config := filepath.Join(b.dir, "config")
	if err := os.Mkdir(config, 0o755); err != nil {
		return b, err
	}
	goMod := fmt.Sprintf("module verify-config\n\ngo 1.26.0\n\nrequire (\n\t%s v0.0.0\n\t%s %s\n\t%s %s\n\t%s %s\n)\n\nreplace %s => %s\n",
		productModule, cmpModule, want[cmpModule], godaModule, want[godaModule], pin.UI.Module, pin.UI.Version, productModule, product)
	goSum, err := os.ReadFile(filepath.Join(product, "go.sum"))
	if err != nil {
		return b, err
	}
	for _, s := range pin.UI.Sums {
		goSum = append(goSum, s+"\n"...)
	}
	for name, text := range map[string]string{"go.mod": goMod, "go.sum": string(goSum), "main.go": asset("config.go.txt")} {
		if err := os.WriteFile(filepath.Join(config, name), []byte(text), 0o644); err != nil {
			return b, err
		}
	}
	got, err := moduleVersions(config, "-mod=mod")
	if err != nil {
		return b, err
	}
	for path, version := range want {
		if path != productModule && got[path] != version {
			return b, fmt.Errorf("the pinned UI raises %s from %s to %s, so %s would not be what is verified%s", path, version, got[path], version, repin)
		}
	}
	if _, err := run1(config, "go", "mod", "download"); err != nil {
		return b, err
	}
	if _, err := run1(config, "go", "mod", "verify"); err != nil {
		return b, err
	}
	if f != nil {
		if err := f.inject(b, config); err != nil {
			return b, err
		}
	}
	b.bin = filepath.Join(b.dir, "goda-cmp")
	if _, err := run1(config, "go", "build", "-mod=mod", pin.UI.Module+"/..."); err != nil {
		return b, fmt.Errorf("the pinned UI does not compile with these versions: %w%s", err, repin)
	}
	if _, err := run1(config, "go", "build", "-mod=mod", "-o", b.bin, "."); err != nil {
		return b, regression{fmt.Errorf("the configuration does not compile: %w", err)}
	}

	// The Vim side, of the same versions as the Go side, and pum.vim by hash.
	for _, m := range []string{godaModule, cmpModule, pin.UI.Module} {
		dir, err := run1(config, "go", "list", "-mod=mod", "-m", "-f", "{{.Dir}}", m)
		if err != nil {
			return b, err
		}
		b.rtp = append(b.rtp, dir)
	}
	b.ui = b.rtp[len(b.rtp)-1]
	pum, err := run1("", "nix", "--extra-experimental-features", "nix-command flakes", "eval", "--raw", "--expr",
		fmt.Sprintf(`"${builtins.fetchTree { type = "github"; owner = %q; repo = %q; rev = %q; narHash = %q; }}"`, pin.Pum.Owner, pin.Pum.Repo, pin.Pum.Rev, pin.Pum.NarHash))
	if err != nil {
		return b, fmt.Errorf("fetch pum.vim: %w", err)
	}
	if !exists(filepath.Join(pum, "autoload", "pum.vim")) {
		return b, fmt.Errorf("no pum.vim in %s", pum)
	}
	b.rtp = append(b.rtp, pum)

	lock, err := flakeRevisions(filepath.Join(product, "flake.lock"))
	if err != nil {
		return b, err
	}
	versions := dict{
		"goModules": got,
		"flakeLock": lock,
		"nvim":      strings.Split(nvimVersion, "\n")[:3],
		"nvimPath":  b.nvim,
		"go":        goVersion,
		"pumVim":    pin.Pum.Rev,
		"source":    os.Getenv("VERIFY_SOURCE"),
	}
	if f != nil {
		versions["fault"] = f.name
	}
	return b, writeJSON(filepath.Join(out, "versions.json"), versions)
}

func flakeRevisions(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var lock struct {
		Nodes map[string]struct {
			Locked struct{ Rev string }
		}
	}
	if err := json.Unmarshal(b, &lock); err != nil {
		return nil, err
	}
	revs := map[string]string{}
	for name, n := range lock.Nodes {
		if n.Locked.Rev != "" {
			revs[name] = n.Locked.Rev
		}
	}
	return revs, nil
}
