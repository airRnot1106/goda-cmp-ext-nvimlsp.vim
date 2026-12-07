package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// fault breaks a throwaway copy of a dependency the way an update could, to
// see that a journey notices. module is a Go module, or "" for Neovim's runtime.
// A fault without a step is a control: an unchanged copy, which must pass.
type fault struct {
	name, module, file, old, new string
	journey                      string
	step                         string // where the journey must fail
}

const (
	vimScript = "autoload/goda_cmp.vim"
	lspClient = "lua/vim/lsp/client.lua"
)

var faults = []fault{
	{"control-goda-cmp", cmpModule, vimScript, "goda_cmp#_done", "goda_cmp#_done", "accept", ""},
	{"control-neovim", "", lspClient, "function Client:exec_cmd", "function Client:exec_cmd", "accept", ""},

	{"cmp-insert-event-dropped", cmpModule, "cmp/options.go", `"TextChangedI", "TextChangedP", `, "", "candidates", "the fast server shows first"},
	{"cmp-context-key-renamed", cmpModule, vimScript, `'input': s:input(),`, `'text': s:input(),`, "candidates", "the fast server shows first"},
	{"cmp-item-key-renamed", cmpModule, "cmp/types.go", "`json:\"kind,omitempty\"`", "`json:\"type,omitempty\"`", "candidates", "the fast server shows first"},
	{"cmp-resolver-not-called", cmpModule, "cmp/plugin.go", "	r, ok := sh.sourceOf(it).(Resolver)\n", "	r, ok := sh.sourceOf(it).(Resolver)\n	ok = false\n", "candidates", "list defaults reach resolve"},
	{"cmp-previewer-dropped", cmpModule, "cmp/plugin.go", `if pv.Kind == "" {`, `if true {`, "preview", "the first item is documented"},
	{"cmp-done-renamed", cmpModule, vimScript, "function! goda_cmp#_done(", "function! goda_cmp#_finished(", "accept", "accepting adds the import"},
	{"cmp-user-data-dropped", cmpModule, "cmp/plugin.go", "out[i].Ref = strconv", "out[i].UserData = nil\n		out[i].Ref = strconv", "accept", "accepting adds the import"},
	{"cmp-skip-next-renamed", cmpModule, vimScript, "function! goda_cmp#skip_next_complete()", "function! goda_cmp#skip_complete()", "accept", "nothing was reported"},
	{"cmp-incomplete-ignored", cmpModule, "cmp/pipeline.go", "incomplete: g.Incomplete", "incomplete: false", "incomplete", "an incomplete list is asked again"},
	{"cmp-params-ignored", cmpModule, "cmp/instance.go", "if len(params) == 0 {", "if true {", "params", "both off: accept"},

	{"goda-request-misrouted", godaModule, "autoload/goda.vim", "return s:rpc(s:route(a:plugin), a:plugin . '.' . a:method, a:000)", "return s:rpc(s:route(a:plugin), a:plugin . '/' . a:method, a:000)", "candidates", "the fast server shows first"},
	{"goda-notify-misrouted", godaModule, "autoload/goda.vim", "let name = a:plugin . '.' . a:method", "let name = a:plugin . '/' . a:method", "candidates", "the fast server shows first"},

	{"nvim-encoding-ignored", "", lspClient, "self.offset_encoding = self.server_capabilities.positionEncoding", "self.offset_encoding = 'utf-16'", "candidates", "the slow server joins in"},
	{"nvim-edits-ignored", "", "lua/vim/lsp/util.lua", "if not next(text_edits) then", "if true then", "accept", "accepting adds the import"},
	{"nvim-command-ignored", "", lspClient, "function Client:exec_cmd(cmd, context, handler)", "function Client:exec_cmd(cmd, context, handler) do return end", "accept", "accepting runs the command"},
	{"nvim-snippet-broken", "", "lua/vim/snippet.lua", "function M.expand(input)", "function M.expand(input) error('broken')", "accept", "accepting expands it"},
	{"nvim-cancel-ignored", "", lspClient, "function Client:cancel_request(id)", "function Client:cancel_request(id) do return true end", "incomplete", "the older one is cancelled"},
}

func (f *fault) inject(b *built, config string) error {
	dst := filepath.Join(b.dir, "faulty")
	var src string
	var err error
	if f.module == "" {
		src, err = run1("", b.nvim, "--clean", "--headless", "+lua io.stdout:write(vim.env.VIMRUNTIME)", "+qa")
	} else {
		src, err = run1(config, "go", "list", "-mod=mod", "-m", "-f", "{{.Dir}}", f.module)
	}
	if err != nil {
		return err
	}
	if err := copyWritable(src, dst); err != nil {
		return err
	}
	path := filepath.Join(dst, f.file)
	text, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("fault %s no longer applies: %w", f.name, err)
	}
	if !strings.Contains(string(text), f.old) {
		return fmt.Errorf("fault %s no longer applies: %s has no %q", f.name, f.file, f.old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(text), f.old, f.new, 1)), 0o644); err != nil {
		return err
	}
	if f.module == "" {
		b.vimruntime = dst
		return nil
	}
	_, err = run1(config, "go", "mod", "edit", "-replace", f.module+"="+dst)
	return err
}

func copyWritable(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		text, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(to, text, 0o644)
	})
}

func faultsMain(product, out, only string) int {
	if os.Getenv("VERIFY_STEP_TIMEOUT") == "" {
		stepTimeout = 4 * time.Second
	}
	code, ran := passed, 0
	for _, f := range faults {
		if only != "" && f.name != only {
			continue
		}
		ran++
		dir := filepath.Join(out, f.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return status(err)
		}
		ev, err := check(product, dir, f.journey, &f)
		switch {
		case err != nil:
			fmt.Printf("NOT VERIFIED %s: %v\n", f.name, err)
			code = unverified
		case f.step == "" && ev.Journeys[0].OK:
			fmt.Printf("PASSED %s: %s passed\n", f.name, f.journey)
		case ev.Journeys[0].OK:
			fmt.Printf("ESCAPED %s: %s passed\n", f.name, f.journey)
			code = max(code, regressed)
		case ev.Journeys[0].Failure.Step != f.step:
			fmt.Printf("ELSEWHERE %s: %s failed at %q, not at %q: %s\n", f.name, f.journey, ev.Journeys[0].Failure.Step, f.step, ev.Journeys[0].Failure.Why)
			code = max(code, regressed)
		default:
			fmt.Printf("DETECTED %s: %s at %q: %s\n", f.name, f.journey, f.step, ev.Journeys[0].Failure.Why)
		}
	}
	if ran == 0 {
		return status(fmt.Errorf("no fault %q", only))
	}
	return code
}
