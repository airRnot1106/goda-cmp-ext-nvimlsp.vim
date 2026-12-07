package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
)

// stepTimeout bounds the wait for one step. A step ends as soon as what it
// waits for is there, so a long bound costs nothing while things work.
var stepTimeout = 20 * time.Second

// State is what the user sees. A step names the whole of it.
type State struct {
	Mode     string   `json:"mode"`
	Lines    []string `json:"lines"`
	Cursor   [2]int   `json:"cursor"`   // line from 1, byte column from 0
	Selected string   `json:"selected"` // the text Select mode replaces
	Popup    *Popup   `json:"popup"`
	Preview  []string `json:"preview"`
	Accepted int      `json:"accepted"` // items accepted so far
}

type Popup struct {
	Col      int      `json:"col"`      // screen column from 0
	Rows     []string `json:"rows"`     // as drawn on the screen, blanks squeezed
	Selected int      `json:"selected"` // row from 0, -1 for none
	Final    bool     `json:"final"`    // every server has answered
}

type Step struct {
	Name  string `json:"name"`
	Keys  string `json:"keys,omitempty"`
	State *State `json:"state,omitempty"`
}

type Failure struct {
	Step string `json:"step"`
	Why  string `json:"why"`
	Want any    `json:"want,omitempty"`
	Got  any    `json:"got,omitempty"`
}

// Result is the evidence of one journey. It holds nothing that differs
// between two runs of the same inputs.
type Result struct {
	Journey  string              `json:"journey"`
	OK       bool                `json:"ok"`
	Steps    []Step              `json:"steps"`
	Servers  map[string][]string `json:"servers"`
	Messages []string            `json:"messages"`
	Log      []string            `json:"godaLog"`
	Failure  *Failure            `json:"failure,omitempty"`
}

type journey struct {
	name    string
	servers []string
	lines   []string
	preview bool
	run     func(j *run)
}

// run is a journey under way.
type run struct {
	journey
	n   *Nvim
	dir string
	res *Result
}

type failed struct{ Failure }

func (j *run) fail(step, why string, want, got any) {
	panic(failed{Failure{step, why, want, got}})
}

func (j *run) observe() (State, observed, error) {
	var s State
	var o observed
	v, err := j.n.lua(asset("observe.lua"))
	if err != nil {
		return s, o, err
	}
	b, _ := json.Marshal(v)
	if err := json.Unmarshal(b, &o); err != nil {
		return s, o, err
	}
	s = State{Mode: o.Mode, Lines: o.Lines, Cursor: o.Cursor, Selected: o.Text, Accepted: o.Accepted}
	if f := o.Popup; f != nil {
		s.Popup = &Popup{Col: f.Col, Rows: j.n.area(f.Row, f.Col, f.Width, f.Height), Selected: o.Selected, Final: o.Final}
	}
	if f := o.Preview; f != nil {
		s.Preview = f.Lines
	}
	return s, o, nil
}

type observed struct {
	Mode     string
	Lines    []string
	Cursor   [2]int
	Popup    *floating
	Preview  *floating
	Selected int
	Text     string
	Accepted int
	Final    bool
	Running  any
	Clients  []string
}

type floating struct {
	Row, Col, Width, Height int
	Lines                   []string
}

// until waits for what check accepts.
func (j *run) until(step string, want any, check func(State, observed) bool) State {
	deadline := time.Now().Add(stepTimeout)
	for {
		s, o, err := j.observe()
		if err == errGone {
			j.fail(step, "Neovim exited", want, nil)
		}
		if err == nil && check(s, o) {
			return s
		}
		if time.Now().After(deadline) {
			if err != nil {
				j.fail(step, err.Error(), want, nil)
			}
			j.fail(step, "did not become so", want, s)
		}
		time.Sleep(3 * time.Millisecond)
	}
}

// press types keys (nvim_input notation) and waits until the user sees want.
func (j *run) press(step, keys string, want State) {
	if _, err := j.n.call("nvim_input", keys); err != nil {
		j.fail(step, err.Error(), want, nil)
	}
	s := j.until(step, want, func(s State, _ observed) bool { return reflect.DeepEqual(s, want) })
	j.res.Steps = append(j.res.Steps, Step{step, keys, &s})
}

// settle waits until the plugin has handled what Neovim told it so far, for a
// step whose point is that nothing happens.
func (j *run) settle(step string) {
	if _, err := j.n.lua(`return vim.fn["goda#request"]("cmp", "sources")`); err != nil {
		j.fail(step, err.Error(), nil, nil)
	}
}

// heard is what a server was asked. Asking twice to resolve the same item is
// one entry: the selection and the preview both ask, in no fixed order.
func (j *run) heard(server string) []string {
	b, _ := os.ReadFile(filepath.Join(j.dir, server+".log"))
	out := []string{}
	for l := range strings.Lines(string(b)) {
		l = strings.TrimSuffix(l, "\n")
		if !(strings.HasPrefix(l, "resolve ") && slices.Contains(out, l)) {
			out = append(out, l)
		}
	}
	return out
}

// hears waits until the server was asked entry.
func (j *run) hears(step, server, entry string) {
	deadline := time.Now().Add(stepTimeout)
	for !slices.Contains(j.heard(server), entry) {
		if time.Now().After(deadline) {
			j.fail(step, "server "+server+" was not asked this", entry, j.heard(server))
		}
		time.Sleep(3 * time.Millisecond)
	}
	j.res.Steps = append(j.res.Steps, Step{Name: step})
}

func (j *run) never(step, server, prefix string) {
	for _, l := range j.heard(server) {
		if strings.HasPrefix(l, prefix) {
			j.fail(step, "server "+server+" must not be asked this", nil, l)
		}
	}
	j.res.Steps = append(j.res.Steps, Step{Name: step})
}

func (j *run) open(gate string) {
	if err := os.WriteFile(filepath.Join(j.dir, gate), nil, 0o644); err != nil {
		panic(err)
	}
}

func menu(col, selected int, rows ...string) *Popup { return &Popup{col, rows, selected, true} }

func (p *Popup) partial() *Popup {
	p.Final = false
	return p
}

func at(line, col int) [2]int { return [2]int{line, col} }

var journeys = []journey{
	{
		name:    "candidates",
		servers: []string{"wide", "narrow"},
		lines:   []string{"const a = 1;"},
		run: func(j *run) {
			text := func(l string) []string { return []string{"const a = 1;", l} }
			const (
				jog  = "jog Method [LSP]"
				join = "join Function [LSP]"
				json = "json Module [LSP]"
				keys = "keys Method [LSP]"
			)
			j.press("open a line", "o", State{Mode: "i", Lines: text(""), Cursor: at(2, 0)})
			j.press("type an emoji", "😀", State{Mode: "i", Lines: text("😀"), Cursor: at(2, 4)})
			// 😀 takes two screen columns, so the popup belongs under column 3.
			j.press("the fast server shows first", ".", State{Mode: "i", Lines: text("😀."), Cursor: at(2, 5), Popup: menu(3, -1, join, json, keys).partial()})
			j.open("narrow-may-answer")
			j.press("the slow server joins in", "", State{Mode: "i", Lines: text("😀."), Cursor: at(2, 5), Popup: menu(3, -1, jog, join, json, keys)})
			j.hears("UTF-16 server gets UTF-16 columns", "wide", `completion "😀." at 1:3 trigger 2.`)
			j.hears("UTF-8 server gets bytes", "narrow", `completion "😀." at 1:5 trigger 2.`)
			j.press("typing narrows", "j", State{Mode: "i", Lines: text("😀.j"), Cursor: at(2, 6), Popup: menu(3, -1, jog, join, json)})
			j.press("typing narrows more", "o", State{Mode: "i", Lines: text("😀.jo"), Cursor: at(2, 7), Popup: menu(3, -1, jog, join)})
			j.press("select the UTF-8 item", "<C-n>", State{Mode: "i", Lines: text("😀.jog"), Cursor: at(2, 8), Popup: menu(3, 0, jog, join)})
			j.press("select the UTF-16 item", "<C-n>", State{Mode: "i", Lines: text("😀.join"), Cursor: at(2, 9), Popup: menu(3, 1, jog, join)})
			j.hears("list defaults reach resolve", "wide", `resolve join data {"from":"wide"}`)
			j.press("accept the UTF-16 item", "<C-y>", State{Mode: "i", Lines: text("😀.join"), Cursor: at(2, 9), Accepted: 1})
			j.settle("after accepting")
			j.press("accepting left it alone", "", State{Mode: "i", Lines: text("😀.join"), Cursor: at(2, 9), Accepted: 1})

			text = func(l string) []string { return []string{"const a = 1;", "😀.join", l} }
			j.press("open another line", "<Esc>o", State{Mode: "i", Lines: text(""), Cursor: at(3, 0), Accepted: 1})
			j.press("type the emoji again", "😀", State{Mode: "i", Lines: text("😀"), Cursor: at(3, 4), Accepted: 1})
			j.press("both answer", ".", State{Mode: "i", Lines: text("😀."), Cursor: at(3, 5), Popup: menu(3, -1, jog, join, json, keys), Accepted: 1})
			j.press("highlight without inserting", "<Down>", State{Mode: "i", Lines: text("😀."), Cursor: at(3, 5), Popup: menu(3, 0, jog, join, json, keys), Accepted: 1})
			j.press("accept the UTF-8 item", "<C-y>", State{Mode: "i", Lines: text("😀.jog"), Cursor: at(3, 8), Accepted: 2})
			j.settle("after accepting")
			j.press("keep typing", ";", State{Mode: "i", Lines: text("😀.jog;"), Cursor: at(3, 9), Accepted: 2})
		},
	},
	{
		name:    "preview",
		servers: []string{"docs"},
		lines:   []string{""},
		preview: true,
		run: func(j *run) {
			const (
				print   = "print Function [LSP]"
				println = "println Function [LSP]"
				pfor    = "pfor~ Snippet [LSP]"
			)
			see := func(line string, col, sel int, preview ...string) State {
				return State{Mode: "i", Lines: []string{line}, Cursor: at(1, col), Popup: menu(0, sel, print, println, pfor), Preview: preview}
			}
			j.press("insert", "i", State{Mode: "i", Lines: []string{""}, Cursor: at(1, 0)})
			j.press("type", "p", see("p", 1, -1))
			j.press("the first item is documented", "<C-n>", see("print", 5, 0, "```vfylang", "func print(s)", "```", "---", "Writes s."))
			j.onScreen("the documentation is drawn", "Writes s.")
			j.hears("the item was resolved", "docs", "resolve print data 1")
			j.press("the next item is documented", "<C-n>", see("println", 7, 1, "Writes s and a newline."))
			j.onScreen("its documentation is drawn", "Writes s and a newline.")
			j.hears("that item was resolved", "docs", "resolve println data 2")
			j.press("a snippet previews what it inserts", "<C-n>", see("pfor", 4, 2, "```vfylang", "pfor i {", "\t", "}", "```"))
			j.press("cancel", "<C-e>", State{Mode: "i", Lines: []string{"p"}, Cursor: at(1, 1)})
		},
	},
	{
		name:    "accept",
		servers: []string{"edits"},
		lines:   []string{"first"},
		run: func(j *run) {
			see := func(row, col, accepted int, popup *Popup, lines ...string) State {
				return State{Mode: "i", Lines: lines, Cursor: at(row, col), Popup: popup, Accepted: accepted}
			}
			// The auto import comes with resolve and moves the cursor's line.
			j.press("open a line", "o", see(2, 0, 0, nil, "first", ""))
			j.press("type", "i", see(2, 1, 0, menu(0, -1, "imported Function [LSP]"), "first", "i"))
			j.press("select", "<C-n>", see(2, 8, 0, menu(0, 0, "imported Function [LSP]"), "first", "imported"))
			j.press("accepting adds the import", "<C-y>", see(3, 8, 1, nil, "import imported", "first", "imported"))
			j.settle("after the import")

			// The edit starts before the keyword: obj. becomes obj->prop.
			base := []string{"import imported", "first", "imported"}
			on := func(l string) []string { return append(slices.Clone(base), l) }
			j.press("open a line for the member", "<Esc>o", see(4, 0, 1, nil, on("")...))
			j.press("type the object", "obj", see(4, 3, 1, nil, on("obj")...))
			j.hears("the object was asked about", "edits", `completion "obj" at 3:3 trigger 1`)
			j.press("type the dot", ".", see(4, 4, 1, menu(3, -1, "prop Property [LSP]"), on("obj.")...))
			j.press("select the member", "<C-n>", see(4, 9, 1, menu(3, 0, "prop Property [LSP]"), on("obj->prop")...))
			j.press("accepting replaces the dot", "<C-y>", see(4, 9, 2, nil, on("obj->prop")...))
			j.settle("after the member")

			// The edit replaces text after the cursor.
			base = on("obj->prop")
			j.press("open a line for the call", "<Esc>o();", see(5, 3, 2, nil, on("();")...))
			j.press("go to its start", "<Esc>0i", see(5, 0, 2, nil, on("();")...))
			j.press("type before the parentheses", "n", see(5, 1, 2, menu(0, -1, "name(v) Function [LSP]"), on("n();")...))
			j.press("select the function", "<C-n>", see(5, 4, 2, menu(0, 0, "name(v) Function [LSP]"), on("name();")...))
			j.press("accepting replaces the parentheses", "<C-y>", see(5, 7, 3, nil, on("name(v);")...))
			j.settle("after the function")

			// The command of the item runs on the server, which edits the buffer.
			base = on("name(v);")
			j.press("open a line for the command", "<Esc>o", see(6, 0, 3, nil, on("")...))
			j.press("type its name", "r", see(6, 1, 3, menu(0, -1, "run Function [LSP]"), on("r")...))
			j.press("select the command", "<C-n>", see(6, 3, 3, menu(0, 0, "run Function [LSP]"), on("run")...))
			base = append([]string{"// verify.run"}, on("run")...)
			j.press("accepting runs the command", "<C-y>", see(7, 3, 4, nil, base...))
			j.hears("the server ran it", "edits", "executeCommand verify.run [7]")
			j.hears("its edit was applied", "edits", "applyEdit applied=true")
			j.settle("after the command")

			// The snippet expands, and Tab walks its tab stops.
			sel := func(col int, text, l string) State {
				s := see(8, col, 5, nil, on(l)...)
				s.Mode, s.Selected = "s", text
				return s
			}
			j.press("open a line for the snippet", "<Esc>o", see(8, 0, 4, nil, on("")...))
			j.press("type the snippet's name", "c", see(8, 1, 4, menu(0, -1, "call~ Function [LSP]"), on("c")...))
			j.press("select the snippet", "<C-n>", see(8, 4, 4, menu(0, 0, "call~ Function [LSP]"), on("call")...))
			j.press("accepting expands it", "<C-y>", sel(5, "arg", "call(arg, n)"))
			j.settle("after the snippet")
			j.press("type over the first tab stop", "x", see(8, 6, 5, nil, on("call(x, n)")...))
			j.press("go to the second tab stop", "<Tab>", sel(8, "n", "call(x, n)"))
			j.press("type over the second tab stop", "9", see(8, 9, 5, nil, on("call(x, 9)")...))
			j.press("leave the snippet", "<Tab>", see(8, 10, 5, nil, on("call(x, 9)")...))

			// The edit covers the parentheses after the cursor and keeps them.
			base = on("call(x, 9)")
			j.press("open a line for the kept parentheses", "<Esc>o();", see(9, 3, 5, nil, on("();")...))
			j.press("go to their start", "<Esc>0i", see(9, 0, 5, nil, on("();")...))
			j.press("type before the kept parentheses", "m", see(9, 1, 5, menu(0, -1, "main() Function [LSP]"), on("m();")...))
			j.press("select the function that keeps them", "<C-n>", see(9, 4, 5, menu(0, 0, "main() Function [LSP]"), on("main();")...))
			j.press("accepting goes past the kept parentheses", "<C-y>", see(9, 6, 6, nil, on("main();")...))
			j.settle("after the kept parentheses")
			j.press("type after the kept parentheses", "+", see(9, 7, 6, nil, on("main()+;")...))
		},
	},
	{
		name:    "incomplete",
		servers: []string{"search"},
		lines:   []string{""},
		run: func(j *run) {
			see := func(line string, popup *Popup) State {
				return State{Mode: "i", Lines: []string{line}, Cursor: at(1, len(line)), Popup: popup}
			}
			row := func(w string) string { return w + " Function [LSP]" }
			j.n.watch("STALE")
			j.press("insert", "i", see("", nil))
			j.press("type", "a", see("a", menu(0, -1, row("apple"), row("azure"))))
			j.press("an incomplete list is asked again", "l", see("al", menu(0, -1, row("alpine"), row("alto"))))
			j.hears("as a follow-up", "search", `completion "al" at 0:2 trigger 3`)
			// The server holds its answer to "alp" back while the user types on.
			j.input("type on", "p")
			j.hears("the server is busy", "search", `completion "alp" at 0:3 trigger 3`)
			j.press("a newer request wins", "h", see("alph", menu(0, -1, row("alpha"), row("alphabet"))))
			j.hears("the older one is cancelled", "search", `cancel "alp"`)
			j.open("late-answer")
			j.hears("its late answer is sent", "search", `gate late-answer opened: answering "alp"`)
			j.press("a complete list is narrowed", "ab", see("alphab", menu(0, -1, row("alphabet"))))
			j.press("select", "<C-n>", see("alphabet", menu(0, 0, row("alphabet"))))
			accepted := see("alphabet", nil)
			accepted.Accepted = 1
			j.press("accept", "<C-y>", accepted)
			j.settle("after accepting")
			j.press("the next word is asked for", "<Esc>ob", State{Mode: "i", Lines: []string{"alphabet", "b"}, Cursor: at(2, 1), Popup: menu(0, -1, row("beta")), Accepted: 1})
			if j.n.seen("STALE") {
				j.fail("the stale answer is never shown", "it was on the screen", nil, nil)
			}
			j.res.Steps = append(j.res.Steps, Step{Name: "the stale answer is never shown"})
		},
	},
	{
		name:    "params",
		servers: []string{"plain"},
		lines:   []string{""},
		run: func(j *run) {
			accepted := 0
			accept := func(step string, before []string, after []string) {
				row := len(before) + 1
				popup := func(sel int) *Popup { return menu(0, sel, "imported Function [LSP]") }
				on := func(l string) []string { return append(slices.Clone(before), l) }
				j.press(step+": open a line", "o", State{Mode: "i", Lines: on(""), Cursor: at(row, 0), Accepted: accepted})
				j.press(step+": type", "i", State{Mode: "i", Lines: on("i"), Cursor: at(row, 1), Popup: popup(-1), Accepted: accepted})
				j.press(step+": select", "<C-n>", State{Mode: "i", Lines: on("imported"), Cursor: at(row, 8), Popup: popup(0), Accepted: accepted})
				accepted++
				want := State{Mode: "i", Lines: after, Cursor: at(len(after), 8), Accepted: accepted}
				j.press(step+": accept", "<C-y>", want)
				j.settle(step)
				j.press(step+": it stays so", "", want)
				want.Mode, want.Cursor = "n", at(len(after), 7)
				j.press(step+": leave insert mode", "<Esc>", want)
			}
			patch := func(params string) {
				_, o, err := j.observe()
				if err != nil {
					j.fail("patch", err.Error(), nil, nil)
				}
				s := State{Mode: "n", Lines: o.Lines, Cursor: o.Cursor, Accepted: accepted}
				j.press("set "+params, ":call goda_cmp#patch_global(#{sourceParams: #{nvimlsp: #{"+params+"}}})<CR>", s)
			}
			patch("enableResolveItem: v:false, enableAdditionalTextEdit: v:false")
			accept("both off", []string{""}, []string{"", "imported"})
			patch("enableAdditionalTextEdit: v:true")
			accept("edits on", []string{"", "imported"}, []string{"import inline", "", "imported", "imported"})
			j.never("nothing was resolved", "plain", "resolve ")
			patch("enableResolveItem: v:true")
			accept("both on", []string{"import inline", "", "imported", "imported"}, []string{"import resolved", "import inline", "", "imported", "imported", "imported"})
			j.hears("the item was resolved", "plain", "resolve imported data ")
		},
	},
}

// input types keys without waiting for anything to show.
func (j *run) input(step, keys string) {
	if _, err := j.n.call("nvim_input", keys); err != nil {
		j.fail(step, err.Error(), nil, nil)
	}
	j.res.Steps = append(j.res.Steps, Step{Name: step, Keys: keys})
}

func (j *run) onScreen(step, text string) {
	deadline := time.Now().Add(stepTimeout)
	for {
		j.n.mu.Lock()
		screen := j.n.text()
		j.n.mu.Unlock()
		if strings.Contains(screen, text) {
			break
		}
		if time.Now().After(deadline) {
			j.fail(step, "not on the screen", text, strings.Split(screen, "\n"))
		}
		time.Sleep(3 * time.Millisecond)
	}
	j.res.Steps = append(j.res.Steps, Step{Name: step})
}

var (
	goTime = regexp.MustCompile(`\d{4}/\d\d/\d\d \d\d:\d\d:\d\d `)
	// goda.vim and goda-cmp log these when a newer completion cancels one that
	// is waiting for Neovim, which depends on the moment and harms nothing.
	superseded = regexp.MustCompile(`goda: response for unknown request \d+$|cmp: .*: context canceled$`)
)

// drive runs one journey in a Neovim of its own. An error means that the
// harness could not start Neovim; a broken feature is in the Result.
func drive(jn journey, b *built, trace *os.File) (res Result, err error) {
	dir := filepath.Join(b.dir, "run", jn.name)
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return res, err
	}
	file := filepath.Join(dir, "sample.vfy")
	if err := os.WriteFile(file, []byte(strings.Join(jn.lines, "\n")+"\n"), 0o644); err != nil {
		return res, err
	}
	self, err := os.Executable()
	if err != nil {
		return res, err
	}
	preview := "0"
	if jn.preview {
		preview = "1"
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "TZ=UTC", "TERM=xterm-256color", "TMPDIR=" + dir,
		"HOME=" + home, "XDG_CONFIG_HOME=" + home + "/config", "XDG_DATA_HOME=" + home + "/data", "XDG_STATE_HOME=" + home + "/state",
		"XDG_CACHE_HOME=" + home + "/cache", "XDG_RUNTIME_DIR=" + home, "XDG_CONFIG_DIRS=" + home, "XDG_DATA_DIRS=" + home,
		"VERIFY_RTP=" + strings.Join(append(slices.Clone(b.rtp), b.asset("rtp")), ","), "VERIFY_UI=" + b.ui, "VERIFY_BIN=" + b.bin, "VERIFY_HARNESS=" + self, "VERIFY_JOURNEY=" + jn.name,
		"VERIFY_SERVERS=" + strings.Join(jn.servers, ","), "VERIFY_DIR=" + dir, "VERIFY_PREVIEW=" + preview,
	}
	if b.vimruntime != "" {
		env = append(env, "VIMRUNTIME="+b.vimruntime)
	}
	fmt.Fprintf(trace, "== %s\n", jn.name)
	n, err := startNvim(b.nvim, []string{"-u", b.asset("init.lua"), "-i", "NONE", "-n", file}, env, dir, trace)
	if err != nil {
		return res, fmt.Errorf("start Neovim: %w", err)
	}
	defer n.stop()

	res = Result{Journey: jn.name, OK: true, Steps: []Step{}, Servers: map[string][]string{}, Messages: []string{}, Log: []string{}}
	j := &run{journey: jn, n: n, dir: dir, res: &res}
	guard := func(f func()) {
		defer func() {
			switch p := recover().(type) {
			case nil:
			case failed:
				if res.Failure == nil {
					res.OK, res.Failure = false, &p.Failure
				}
			default:
				panic(p)
			}
		}()
		f()
	}
	guard(func() {
		want := slices.Sorted(slices.Values(jn.servers))
		j.until("start: goda-cmp runs and the servers are attached", want, func(_ State, o observed) bool {
			return (o.Running == true || o.Running == float64(1)) && slices.Equal(o.Clients, want)
		})
		jn.run(j)
	})
	// Errors that show nowhere else: goda.vim's log and :messages.
	guard(func() {
		const step = "nothing was reported"
		v, err := n.lua(`return { log = vim.fn["goda#log"](), messages = vim.split(vim.fn.execute "messages", "\n", { trimempty = true }) }`)
		if err != nil {
			j.fail(step, err.Error(), nil, nil)
		}
		clean := func(v any) []string {
			out := []string{}
			l, _ := v.([]any)
			for _, s := range l {
				line := goTime.ReplaceAllString(b.clean(fmt.Sprint(s)), "")
				if !superseded.MatchString(line) {
					out = append(out, line)
				}
			}
			return out
		}
		m := v.(map[string]any)
		res.Log, res.Messages = clean(m["log"]), clean(m["messages"])
		if len(res.Log) > 0 {
			j.fail(step, "goda.vim logged something", []string{}, res.Log)
		}
		if len(res.Messages) > 0 {
			j.fail(step, "Neovim showed messages", []string{}, res.Messages)
		}
	})
	for _, s := range jn.servers {
		res.Servers[s] = j.heard(s)
	}
	n.mu.Lock()
	fmt.Fprintln(trace, n.text())
	n.mu.Unlock()
	return res, nil
}
