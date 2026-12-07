package main

// What a fake server says in a journey.
type scenario struct {
	encoding string
	complete func(r request) any
	resolve  func(label string) dict // nil: no resolveProvider
	commands []string
	// gates holds the answer for a text back until the driver creates the file.
	gates map[string]string
}

func item(label string, kind int, sort string, more ...dict) dict {
	it := dict{"label": label, "kind": kind, "sortText": sort}
	for _, m := range more {
		for k, v := range m {
			it[k] = v
		}
	}
	return it
}

// LSP CompletionItemKind.
const (
	method   = 2
	function = 3
	module   = 9
	property = 10
	snippet  = 15
)

var scenarios = map[string]scenario{
	// Two servers that count columns differently on a line with an emoji.
	"candidates/wide": {
		encoding: "utf-16",
		complete: func(r request) any {
			if r.before != "😀." {
				return nil
			}
			return dict{
				"isIncomplete": false,
				"itemDefaults": dict{"editRange": r.span("😀.", "😀."), "data": dict{"from": "wide"}},
				"items":        []dict{item("join", function, "2"), item("json", module, "3"), item("keys", method, "4")},
			}
		},
		resolve: func(string) dict { return nil },
	},
	"candidates/narrow": {
		encoding: "utf-8",
		gates:    map[string]string{"😀.": "narrow-may-answer"},
		complete: func(r request) any {
			if r.before != "😀." {
				return nil
			}
			return []dict{item("jog", method, "1", dict{"textEdit": dict{"newText": "jog", "range": r.span("😀.", "😀.")}})}
		},
	},

	"preview/docs": {
		encoding: "utf-16",
		complete: func(r request) any {
			return []dict{
				item("print", function, "1", dict{"data": 1}),
				item("println", function, "2", dict{"data": 2}),
				item("pfor", snippet, "3", dict{"insertTextFormat": 2, "insertText": "pfor ${1:i} {\n\t$0\n}"}),
			}
		},
		resolve: func(label string) dict {
			switch label {
			case "print":
				return dict{"detail": "func print(s)", "documentation": dict{"kind": "markdown", "value": "Writes s."}}
			case "println":
				return dict{"documentation": "Writes s and a newline."}
			}
			return nil
		},
	},

	"accept/edits": {
		encoding: "utf-16",
		commands: []string{"verify.run"},
		complete: func(r request) any {
			switch r.before {
			case "i":
				return []dict{item("imported", function, "1", dict{"data": "auto-import"})}
			case "obj.":
				return []dict{item("prop", property, "1", dict{"filterText": "prop", "textEdit": dict{"newText": "->prop", "range": r.span("obj", "obj.")}})}
			case "n":
				return []dict{item("name(v)", function, "1", dict{"textEdit": dict{"newText": "name(v)", "range": r.span("", "n()")}})}
			case "m":
				return []dict{item("main()", function, "1", dict{"textEdit": dict{"newText": "main()", "range": r.span("", "m()")}})}
			case "r":
				return []dict{item("run", function, "1", dict{"command": dict{"title": "Run", "command": "verify.run", "arguments": []int{7}}})}
			case "c":
				return []dict{item("call", function, "1", dict{"insertTextFormat": 2, "insertText": "call(${1:arg}, ${2:n})$0"})}
			}
			return nil
		},
		resolve: func(label string) dict {
			if label == "imported" {
				return dict{"additionalTextEdits": []dict{insertLine("import imported")}}
			}
			return nil
		},
	},

	"incomplete/search": {
		encoding: "utf-16",
		gates:    map[string]string{"alp": "late-answer"},
		complete: func(r request) any {
			list := func(incomplete bool, labels ...string) any {
				items := []dict{}
				for _, l := range labels {
					items = append(items, item(l, function, l))
				}
				return dict{"isIncomplete": incomplete, "items": items}
			}
			switch r.before {
			case "a":
				return list(true, "apple", "azure")
			case "al":
				return list(true, "alpine", "alto")
			case "alp":
				return list(true, "alphSTALE")
			case "alph":
				return list(false, "alpha", "alphabet")
			case "b":
				return list(false, "beta")
			}
			return nil
		},
	},

	"params/plain": {
		encoding: "utf-16",
		complete: func(r request) any {
			if r.before != "i" {
				return nil
			}
			return []dict{item("imported", function, "1", dict{"additionalTextEdits": []dict{insertLine("import inline")}})}
		},
		resolve: func(string) dict {
			return dict{"additionalTextEdits": []dict{insertLine("import resolved")}}
		},
	},
}
