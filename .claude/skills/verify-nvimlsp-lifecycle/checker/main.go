// Command checker runs the checks of this skill. scripts/check builds and
// starts it inside the development shell of flake.nix.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What a line says. The first three are scripts/check's exit codes; review
// exits as cannot.
const (
	pass   = 0
	broken = 1
	cannot = 2
	review = 3
)

const (
	goda    = "github.com/Shougo/goda.vim"
	godaCmp = "github.com/Shougo/goda-cmp.vim"
	source  = "ext/source/nvimlsp"
)

var (
	tmp, skill, root string
	found            = map[int]int{}     // verdict -> how many lines said so
	checked          = map[string]bool{} // the conformance checks that gave a result
)

func say(verdict int, format string, a ...any) {
	word := map[int]string{pass: "pass", broken: "BROKEN", cannot: "CANNOT CHECK", review: "REVIEW"}[verdict]
	found[verdict]++
	fmt.Printf("%-13s%s\n", word, fmt.Sprintf(format, a...))
}

// result is the outcome of one conformance check.
func result(verdict int, name, detail string) {
	checked[name] = true
	say(verdict, "%s%s", name, detail)
	if verdict != broken {
		return
	}
	for _, e := range experiments {
		if e.off == name {
			fmt.Printf("    the model needs it for the promise %s\n", e.refutes)
		}
	}
}

func main() {
	tmp, skill, root = os.Args[1], os.Args[2], os.Args[3]
	switch os.Args[4] {
	case "--record":
		record()
	case "--model":
		versions()
		conformance()
		model()
		coverage()
	default:
		versions()
		conformance()
		coverage()
	}
	verdict := pass
	switch {
	case found[broken] > 0:
		verdict = broken
		fmt.Println("\nBROKEN: a promise of model/Lifecycle.tla no longer holds")
	case found[cannot] > 0:
		verdict = cannot
		fmt.Println("\nCANNOT CHECK: this is not a pass")
	case found[review] > 0:
		verdict = cannot
		fmt.Println("\nREVIEW NEEDED: this is not a pass. No check broke, but the model must be reviewed: see SKILL.md")
	default:
		fmt.Println("\nPASS")
	}
	if err := os.WriteFile(filepath.Join(tmp, "verdict"), []byte(strconv.Itoa(verdict)), 0o600); err != nil {
		fmt.Println(err)
	}
}

func run(dir string, env []string, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, append(os.Environ(), env...), 5*time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		err = fmt.Errorf("stopped after %v", timeout)
	}
	return string(out), err
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n    ")
}

func moduleDir(module string) string {
	out, err := run(root, nil, time.Minute, "go", "list", "-m", "-f", "{{.Dir}}", module)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func versions() {
	for _, c := range [][]string{
		{"go", "list", "-m", goda, godaCmp},
		{"go", "version"},
		{"nvim", "--version"},
	} {
		out, err := run(root, nil, time.Minute, c[0], c[1:]...)
		if err != nil {
			say(cannot, "%s: %v\n%s", strings.Join(c, " "), err, indent(out))
			continue
		}
		if c[0] == "nvim" {
			out, _, _ = strings.Cut(out, "\n")
		}
		fmt.Println(strings.TrimSpace(out))
	}
}

// --- Conformance -----------------------------------------------------------

func conformance() {
	fmt.Println("\n== The assumptions, on the dependencies of this checkout")
	bin := filepath.Join(tmp, "lifecycle.test")
	replace := map[string]string{
		filepath.Join(root, source, "lifecycle_test.go"): filepath.Join(skill, "conform", "lifecycle_test.go"),
	}
	tests, _ := filepath.Glob(filepath.Join(root, source, "*_test.go"))
	for _, t := range tests {
		replace[t] = "" // leave it out
	}
	overlay, _ := json.Marshal(map[string]any{"Replace": replace})
	overlayFile := filepath.Join(tmp, "overlay.json")
	_ = os.WriteFile(overlayFile, overlay, 0o600)
	if out, err := run(root, nil, 10*time.Minute, "go", "test", "-c", "-p", "1", "-vet=off", "-overlay", overlayFile, "-o", bin, "./"+source); err != nil {
		say(cannot, "the conformance tests do not build against these dependencies:\n%s", indent(out))
		return
	}
	goTests(bin)

	gd, cd := moduleDir(goda), moduleDir(godaCmp)
	if gd == "" || cd == "" {
		say(cannot, "go list does not find the sources of %s and %s", goda, godaCmp)
		return
	}
	var env []string
	for _, v := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR"} {
		dir := filepath.Join(tmp, "xdg", v)
		_ = os.MkdirAll(dir, 0o700)
		env = append(env, v+"="+dir)
	}
	env = append(env, "CONFORM="+filepath.Join(skill, "conform"), "SOURCE="+filepath.Join(root, source))
	nvim(env, "editor.lua", "StepEachClientOnce", "StepSyncAnswer", "StepPollChecksText", "StepCancel", "StepStartSweeps")
	nvim(append(env, "NVIMLSP_PLUGIN=1", "NVIMLSP_BIN="+bin, "GODA_RTP="+gd, "GODA_CMP_RTP="+cd), "blocked.lua",
		"BlockedByNotification")
	assumptions()
}

// assumptions says which parts of the model nothing holds to the real code.
func assumptions() {
	tried := map[string]bool{}
	for _, e := range experiments {
		tried[e.off] = true
		if e.what == ofDependency && !checked[e.off] {
			say(cannot, "the model assumes %s, and no check in conform/ with that name gave a result", e.off)
		}
	}
	for _, c := range constants {
		if !tried[c] {
			say(cannot, "no experiment shows what breaks without %s", c)
		}
	}
}

var findingLine = regexp.MustCompile(`FINDING (F\d) (\w+): (\w+)`)

func findings(out string, want ...string) {
	seen := map[string]bool{}
	for _, m := range findingLine.FindAllStringSubmatch(out, -1) {
		seen[m[1]+" "+m[2]] = true
		if m[3] == "present" {
			fmt.Printf("%-13s%s is still there (%s)\n", "finding", m[1], m[2])
		} else {
			say(review, "finding %s (%s) is gone: update SKILL.md and the model", m[1], m[2])
		}
	}
	for _, w := range want {
		if !seen[w] {
			say(cannot, "finding %s was not looked for", w)
		}
	}
}

func goTests(bin string) {
	out, runErr := run(tmp, nil, 3*time.Minute, bin, "-test.v", "-test.timeout=150s")
	bodies := regexp.MustCompile(`(?m)^=== RUN   `).Split(out, -1)
	results := regexp.MustCompile(`(?m)^--- (PASS|FAIL|SKIP): (\w+)`)
	seen := map[string]bool{}
	for _, body := range bodies {
		m := results.FindStringSubmatch(body)
		if m == nil {
			continue
		}
		name := strings.TrimPrefix(m[2], "Test")
		seen[name] = true
		switch {
		case m[1] == "FAIL":
			result(broken, name, "\n"+indent(body))
		case m[1] == "SKIP":
			result(cannot, name, " was skipped")
		case strings.HasPrefix(name, "Note"):
			if _, note, ok := strings.Cut(body, "NOTE: "); ok {
				line, _, _ := strings.Cut(note, "\n")
				fmt.Printf("%-13s%s\n", "note", line)
			}
		case !strings.HasPrefix(name, "Finding"):
			result(pass, name, "")
		}
	}
	for _, name := range []string{"NoteGatherOutsideNotification", "FindingF1", "FindingF2"} {
		if !seen[name] {
			say(cannot, "%s gave no result (%v)\n%s", name, runErr, indent(out))
		}
	}
	findings(out, "F1 go", "F2 go")
}

func nvim(env []string, script string, names ...string) {
	dir, _ := os.MkdirTemp(tmp, "nvim")
	out, err := run(dir, env, 3*time.Minute, "nvim", "-u", "NONE", "-i", "NONE", "-n", "-l", filepath.Join(skill, "conform", script))
	line := regexp.MustCompile(`(?m)^(PASS|FAIL|CANNOT) (\w+)((?:.|\n    )*)`)
	seen := map[string]bool{}
	for _, m := range line.FindAllStringSubmatch(strings.ReplaceAll(out, "\r\n", "\n"), -1) {
		seen[m[2]] = true
		result(map[string]int{"PASS": pass, "FAIL": broken, "CANNOT": cannot}[m[1]], m[2], m[3])
	}
	for _, name := range names {
		if !seen[name] {
			say(cannot, "%s gave no result (%v)\n%s", name, err, indent(out))
		}
	}
	if !strings.Contains(out, "\nEND") {
		say(cannot, "%s did not run to its end (%v)\n%s", script, err, indent(out))
	}
	if script == "editor.lua" {
		findings(out, "F1 lua")
	}
}

// --- Model -----------------------------------------------------------------

var constants = []string{
	"TickMovesWithText", "UiDropsOldText", "EngineDropsOldRequest", "EngineReasksIncomplete", "EngineShowsNonEmptyList",
	"EngineReplacesEmit", "EngineBoundsGather", "NotifyIsRun", "BlockedEditorServesCalls", "WaitRunsCallbacks",
	"CallbackAtMostOnce", "GatherOutsideNotification",
	"PollChecksText", "PollWaits", "PollNeedsEveryAnswer", "StartSweeps", "AwaitCancels", "AskSeesSyncAnswer",
}

var promises = []string{
	"NoOldTextShown", "NoPlaceholderShown", "NoSupersededShown", "OldAnswerKeepsPopup", "NoAnswerTwice", "NoAnswerLost",
	"EveryRequestEnds", "BlockedEditorGetsAnswer", "KnownRequestIsForgotten", "UnknownRequestIsSwept",
}

// fewest is how many states a full run must visit at least.
const fewest = 300_000

// experiment is one run of TLC: off are the constants that are FALSE, and
// refutes is the invariant TLC must refute ("" none: all promises must hold).
type experiment struct {
	what, off, refutes string
}

const ofDependency = "needed of a dependency"

var experiments = []experiment{
	{"the promises hold", "", ""},
	{"the promises hold", "GatherOutsideNotification", ""},

	{ofDependency, "TickMovesWithText", "NoOldTextShown"},
	{ofDependency, "UiDropsOldText", "NoOldTextShown"},
	{ofDependency, "EngineDropsOldRequest", "NoSupersededShown"},
	{ofDependency, "EngineReasksIncomplete", "NoPlaceholderShown"},
	{ofDependency, "EngineShowsNonEmptyList", "OldAnswerKeepsPopup"},
	{ofDependency, "EngineReplacesEmit", "NoAnswerTwice"},
	{ofDependency, "EngineBoundsGather", "EveryRequestEnds"},
	{ofDependency, "NotifyIsRun", "KnownRequestIsForgotten"},
	{ofDependency, "BlockedEditorServesCalls", "BlockedEditorGetsAnswer"},
	{ofDependency, "WaitRunsCallbacks", "BlockedEditorGetsAnswer"},
	{ofDependency, "CallbackAtMostOnce", "NoAnswerTwice"},

	{"needed of the product", "PollChecksText", "OldAnswerKeepsPopup"},
	{"needed of the product", "PollWaits", "BlockedEditorGetsAnswer"},
	{"needed of the product", "PollNeedsEveryAnswer", "NoAnswerLost"},
	{"needed of the product", "StartSweeps", "UnknownRequestIsSwept"},
	{"needed of the product", "AwaitCancels", "KnownRequestIsForgotten"},
	{"needed of the product", "AskSeesSyncAnswer", "BlockedEditorGetsAnswer"},

	{"finding F1", "", "NothingStaysPending"},
	{"finding F2", "", "OldTextKeepsPopup"},

	{"the model reaches", "", "SceneBothClientsShown"},
	{"the model reaches", "", "SceneStale"},
	{"the model reaches", "", "SceneBlockedAnswered"},
	{"the model reaches", "", "SceneUnknownSwept"},
	{"the model reaches", "", "SceneCancelled"},
}

// findTLC reads the wrapper tlc of nixpkgs for what it runs. The wrapper itself
// asks for a garbage collector on every core.
func findTLC() (java, jar string, err error) {
	path, err := exec.LookPath("tlc")
	if err != nil {
		return "", "", err
	}
	wrapper, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	java = regexp.MustCompile(`/nix/store/\S+/bin/java\b`).FindString(string(wrapper))
	jar = regexp.MustCompile(`/nix/store/[^\s:"]+/tla2tools\.jar`).FindString(string(wrapper))
	if java == "" || jar == "" {
		return "", "", fmt.Errorf("%s names no java and tla2tools.jar", path)
	}
	return java, jar, nil
}

func tlc(i int, e experiment) (out string, states int, err error) {
	dir := filepath.Join(tmp, "tlc", strconv.Itoa(i))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	spec, err := os.ReadFile(filepath.Join(skill, "model", "Lifecycle.tla"))
	if err != nil {
		return "", 0, err
	}
	var cfg strings.Builder
	cfg.WriteString("SPECIFICATION Spec\nCHECK_DEADLOCK FALSE\nSYMMETRY Alike\nCONSTANTS\n  Last = 2\n  Client = {c1, c2}\n  MaxText = 2\n")
	for _, c := range constants {
		fmt.Fprintf(&cfg, "  %s = %s\n", c, strings.ToUpper(strconv.FormatBool(c != e.off)))
	}
	invariants := promises
	if e.refutes != "" {
		invariants = []string{e.refutes}
	}
	cfg.WriteString("INVARIANTS " + strings.Join(invariants, " ") + "\n")
	for name, body := range map[string][]byte{"Lifecycle.tla": spec, "Lifecycle.cfg": []byte(cfg.String())} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			return "", 0, err
		}
	}
	java, jar, err := findTLC()
	if err != nil {
		return "", 0, err
	}
	args := []string{"-XX:+UseSerialGC", "-Xmx4g", "-Djava.io.tmpdir=" + dir, "-cp", jar, "tlc2.TLC", "-workers", "1", "-fp", "0", "-metadir", filepath.Join(dir, "meta"), "-config", "Lifecycle.cfg"}
	if e.refutes == "" {
		args = append(args, "-coverage", "1")
	}
	out, err = run(dir, nil, 15*time.Minute, java, append(args, "Lifecycle.tla")...)
	for _, m := range regexp.MustCompile(`([\d,]+) distinct states found`).FindAllStringSubmatch(out, -1) {
		states, _ = strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
	}
	return out, states, err
}

var (
	refuted = regexp.MustCompile(`Error: Invariant (\w+) is violated`)
	// The last coverage report of TLC: <Action line ...>: distinct:generated
	action  = regexp.MustCompile(`(?m)^<(\w+) line \d+.*>: (\d+):(\d+)`)
	step    = regexp.MustCompile(`(?m)^State \d+: <.*`)
	actions = []string{"Edit", "RunCancels", "Complete", "Request", "Dequeue", "RunStart", "RunPoll", "GetsId", "GetsAnswer", "TimesOut", "GivesUp", "Show", "ServerAnswers", "RunCallback"}
)

func judge(e experiment, out string, states int, err error) {
	label := e.what
	if e.off != "" {
		label += ": " + e.off
	}
	got := ""
	if m := refuted.FindStringSubmatch(out); m != nil {
		got = m[1]
	}
	if e.refutes == "" {
		switch {
		case got != "":
			say(broken, "%s: the model breaks %s\n%s", label, got, indent(strings.Join(step.FindAllString(out, -1), "\n")))
		case err != nil || !strings.Contains(out, "Model checking completed. No error has been found."):
			say(cannot, "%s: TLC failed (%v)\n%s", label, err, indent(out))
		case states < fewest:
			say(cannot, "%s: TLC visited %d states, fewer than %d: the model is all but empty", label, states, fewest)
		default:
			taken := map[string]int{}
			for _, m := range action.FindAllStringSubmatch(out, -1) {
				taken[m[1]], _ = strconv.Atoi(m[3])
			}
			for _, a := range actions {
				if taken[a] == 0 {
					say(cannot, "%s: the action %s is never taken", label, a)
					return
				}
			}
			if e.off != "" {
				label += " = FALSE"
			}
			say(pass, "%s (%d promises, %d states)", label, len(promises), states)
		}
		return
	}
	switch {
	case got == e.refutes && e.off != "":
		say(pass, "%s: without it, %s breaks (%d states)", label, got, states)
	case got == e.refutes && strings.HasPrefix(e.what, "finding"):
		fmt.Printf("%-13s%s: the model breaks %s (%d states)\n", "finding", e.what, got, states)
	case got == e.refutes:
		say(pass, "%s: %s (%d states)", label, strings.TrimPrefix(got, "Scene"), states)
	case err == nil:
		say(cannot, "%s: TLC does not refute %s: the model lost the case", label, e.refutes)
	default:
		say(cannot, "%s: TLC failed (%v)\n%s", label, err, indent(out))
	}
}

func model() {
	fmt.Println("\n== The model")
	// One TLC at a time, on one core: the check must not take over the machine.
	for i, e := range experiments {
		out, states, err := tlc(i, e)
		judge(e, out, states, err)
	}
}

// --- Coverage --------------------------------------------------------------

// covered is the code that model/Lifecycle.tla describes. A path that starts
// with "goda-cmp/" is in the module goda-cmp.vim: no test can show that its
// functions drop a superseded request in every order.
var covered = []string{
	source + "/nvimlsp.go GatherStream await start poll resolve",
	source + "/item.go placeholder",
	source + "/nvimlsp.lua register ask is_stale M.cancel M.start M.resolve M.poll",
	"goda-cmp/cmp/plugin.go complete gather",
}

func locate(path string) string {
	if rest, ok := strings.CutPrefix(path, "goda-cmp/"); ok {
		return filepath.Join(moduleDir(godaCmp), rest)
	}
	return filepath.Join(root, path)
}

// hashes returns the hash of each covered function, without its comments:
// "missing" when it is not there.
func hashes() (map[string]string, error) {
	out := map[string]string{}
	for _, c := range covered {
		fields := strings.Fields(c)
		src, err := os.ReadFile(locate(fields[0]))
		if err != nil {
			return nil, err
		}
		for _, name := range fields[1:] {
			var body string
			if strings.HasSuffix(fields[0], ".lua") {
				body = luaFunction(string(src), name)
			} else if body, err = goFunction(src, name); err != nil {
				return nil, err
			}
			sum := "missing"
			if body != "" {
				sum = fmt.Sprintf("%x", sha256.Sum256([]byte(body)))[:16]
			}
			out[fields[0]+" "+name] = sum
		}
	}
	spec, err := os.ReadFile(filepath.Join(skill, "model", "Lifecycle.tla"))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(fmt.Append(spec, constants, promises, experiments))
	out["model/Lifecycle.tla experiments"] = fmt.Sprintf("%x", sum)[:16]
	return out, nil
}

func goFunction(src []byte, name string) (string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == name {
			if err := printer.Fprint(&b, fset, fn); err != nil {
				return "", err
			}
		}
	}
	return b.String(), nil
}

func luaFunction(src, name string) string {
	m := regexp.MustCompile(`(?ms)^(?:local )?function ` + regexp.QuoteMeta(name) + `\(.*?^end$`).FindString(src)
	return regexp.MustCompile(`(?m)^\s*--.*\n`).ReplaceAllString(m, "")
}

func coverageFile() string { return filepath.Join(skill, "coverage.txt") }

func coverage() {
	fmt.Println("\n== The model and the code that it describes, since the last --record")
	now, err := hashes()
	if err != nil {
		say(cannot, "%v", err)
		return
	}
	text, err := os.ReadFile(coverageFile())
	if err != nil {
		say(cannot, "%v", err)
		return
	}
	then, commit := map[string]string{}, ""
	for line := range strings.Lines(string(text)) {
		f := strings.Fields(line)
		switch {
		case len(f) == 2 && f[0] == "commit":
			commit = f[1]
		case len(f) == 3:
			then[f[0]+" "+f[1]] = f[2]
		}
	}
	changed := 0
	for _, key := range slices.Sorted(maps.Keys(now)) {
		if now[key] != then[key] || now[key] == "missing" {
			changed++
			say(review, "%s changed since %.7s", key, commit)
		}
	}
	if changed == 0 {
		say(pass, "the model and %d functions are as they were at %.7s, where TLC passed", len(now)-1, commit)
	}
}

func record() {
	if out, err := run(root, nil, time.Minute, "git", "status", "--porcelain", "--", source, "go.mod", "go.sum", "flake.lock"); err != nil || out != "" {
		say(cannot, "commit the change first: the record names a commit\n%s", indent(out))
		return
	}
	commit, err := run(root, nil, time.Minute, "git", "rev-parse", "HEAD")
	if err != nil {
		say(cannot, "git rev-parse HEAD: %v", err)
		return
	}
	now, err := hashes()
	if err != nil {
		say(cannot, "%v", err)
		return
	}
	for _, part := range []func(){conformance, model} {
		if part(); found[broken]+found[cannot] > 0 {
			return
		}
	}
	var b strings.Builder
	b.WriteString("commit " + strings.TrimSpace(commit) + "\n")
	for _, key := range slices.Sorted(maps.Keys(now)) {
		if now[key] == "missing" {
			say(cannot, "%s is missing", key)
		}
		b.WriteString(key + " " + now[key] + "\n")
	}
	if found[cannot] > 0 {
		return
	}
	if err := os.WriteFile(coverageFile(), []byte(b.String()), 0o644); err != nil {
		say(cannot, "%v", err)
		return
	}
	say(pass, "recorded the model and %d functions at %.7s", len(now)-1, commit)
}
