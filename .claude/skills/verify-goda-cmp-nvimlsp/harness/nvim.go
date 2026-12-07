package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	columns = 100
	rows    = 30
)

// Nvim is a Neovim the harness is the UI of, as a graphical Neovim is: keys
// go in with nvim_input, and the screen comes back as redraw events.
type Nvim struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	exited chan struct{}

	mu      sync.Mutex
	nextID  int
	waiting map[int64]chan reply
	screen  [][]string
	watched map[string]bool // text to look for in every frame -> seen
}

type reply struct {
	err    any
	result any
}

var errGone = errors.New("Neovim exited")

func startNvim(bin string, args, env []string, dir string, stderr io.Writer) (*Nvim, error) {
	n := &Nvim{exited: make(chan struct{}), waiting: map[int64]chan reply{}, watched: map[string]bool{}}
	n.resize(columns, rows)
	n.cmd = exec.Command(bin, append([]string{"--embed"}, args...)...)
	n.cmd.Env, n.cmd.Dir, n.cmd.Stderr = env, dir, stderr
	n.cmd.WaitDelay = 2 * time.Second
	out, err := n.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if n.in, err = n.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	if err := n.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		n.read(bufio.NewReader(out))
		n.cmd.Wait()
		n.mu.Lock()
		close(n.exited)
		n.mu.Unlock()
	}()
	if _, err := n.call("nvim_ui_attach", columns, rows, map[string]any{"ext_linegrid": true, "rgb": true}); err != nil {
		n.stop()
		return nil, err
	}
	return n, nil
}

func (n *Nvim) read(r *bufio.Reader) {
	for {
		v, err := decode(r)
		if err != nil {
			return
		}
		m, ok := v.([]any)
		if !ok || len(m) < 3 {
			return
		}
		switch m[0] {
		case int64(1):
			n.mu.Lock()
			ch := n.waiting[m[1].(int64)]
			delete(n.waiting, m[1].(int64))
			n.mu.Unlock()
			if ch != nil {
				ch <- reply{m[2], m[3]}
			}
		case int64(2):
			if m[1] == "redraw" {
				n.redraw(m[2].([]any))
			}
		}
	}
}

func (n *Nvim) call(method string, args ...any) (any, error) {
	ch := make(chan reply, 1)
	n.mu.Lock()
	n.nextID++
	id := n.nextID
	n.waiting[int64(id)] = ch
	_, err := n.in.Write(encode(nil, []any{0, id, method, args}))
	n.mu.Unlock()
	if err != nil {
		return nil, errGone
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, fmt.Errorf("%s: %v", method, r.err)
		}
		return r.result, nil
	case <-n.exited:
		return nil, errGone
	case <-time.After(stepTimeout):
		return nil, fmt.Errorf("%s: no answer within %v", method, stepTimeout)
	}
}

func (n *Nvim) lua(code string, args ...any) (any, error) {
	if args == nil {
		args = []any{}
	}
	return n.call("nvim_exec_lua", code, args)
}

// stop quits Neovim, which stops the plugin binary and the language servers.
func (n *Nvim) stop() {
	n.mu.Lock()
	n.in.Write(encode(nil, []any{2, "nvim_command", []any{"qall!"}}))
	n.mu.Unlock()
	select {
	case <-n.exited:
	case <-time.After(10 * time.Second):
		n.cmd.Process.Kill()
		<-n.exited
	}
}

func (n *Nvim) resize(w, h int) {
	n.screen = make([][]string, h)
	for i := range n.screen {
		n.screen[i] = make([]string, w)
		n.clearRow(i)
	}
}

func (n *Nvim) clearRow(i int) {
	for c := range n.screen[i] {
		n.screen[i][c] = " "
	}
}

func (n *Nvim) redraw(batch []any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	num := func(v any) int { i, _ := v.(int64); return int(i) }
	for _, e := range batch {
		ev := e.([]any)
		for _, a := range ev[1:] {
			args, _ := a.([]any)
			switch ev[0] {
			case "grid_resize":
				n.resize(num(args[1]), num(args[2]))
			case "grid_clear":
				for i := range n.screen {
					n.clearRow(i)
				}
			case "grid_line":
				row, col := num(args[1]), num(args[2])
				for _, c := range args[3].([]any) {
					cell := c.([]any)
					repeat := 1
					if len(cell) > 2 {
						repeat = num(cell[2])
					}
					for range repeat {
						n.screen[row][col] = cell[0].(string)
						col++
					}
				}
			case "grid_scroll":
				top, bot, left, right, by := num(args[1]), num(args[2]), num(args[3]), num(args[4]), num(args[5])
				if by > 0 {
					for r := top; r < bot-by; r++ {
						copy(n.screen[r][left:right], n.screen[r+by][left:right])
					}
				} else {
					for r := bot - 1; r >= top-by; r-- {
						copy(n.screen[r][left:right], n.screen[r+by][left:right])
					}
				}
			case "flush":
				text := n.text()
				for w := range n.watched {
					if strings.Contains(text, w) {
						n.watched[w] = true
					}
				}
			}
		}
	}
}

func (n *Nvim) text() string {
	var b strings.Builder
	for _, r := range n.screen {
		b.WriteString(strings.TrimRight(strings.Join(r, ""), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

// area is the text the screen shows in a rectangle, one string per row.
func (n *Nvim) area(row, col, w, h int) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []string{}
	for r := row; r < row+h && r < len(n.screen); r++ {
		line := n.screen[r]
		out = append(out, strings.Join(strings.Fields(strings.Join(line[min(col, len(line)):min(col+w, len(line))], "")), " "))
	}
	return out
}

func (n *Nvim) watch(s string) {
	n.mu.Lock()
	n.watched[s] = false
	n.mu.Unlock()
}

func (n *Nvim) seen(s string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.watched[s]
}
