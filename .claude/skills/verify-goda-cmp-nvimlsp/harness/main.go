// Command harness verifies the nvimlsp source in a real Neovim. scripts/verify
// runs it in the development shell of the flake.lock under test.
//
//	harness run    -product DIR -out DIR [-only JOURNEY]
//	harness doctor -product DIR -out DIR
//	harness faults -product DIR -out DIR [-only FAULT]
//	harness lsp JOURNEY SERVER DIR
package main

import (
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

//go:embed assets
var assets embed.FS

func asset(name string) string {
	b, err := assets.ReadFile("assets/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// The exit statuses.
const (
	passed     = 0
	regressed  = 1
	unverified = 2
)

// regression is an error that is the fault of a dependency or the product.
type regression struct{ error }

func main() {
	if len(os.Args) == 5 && os.Args[1] == "lsp" {
		if err := runServer(os.Args[2], os.Args[3], os.Args[4]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: harness run|doctor|faults")
		os.Exit(unverified)
	}
	fs := flag.NewFlagSet("harness", flag.ExitOnError) // exits with 2
	product := fs.String("product", "", "the copy of the product and the go.mod under test")
	out := fs.String("out", "", "where the evidence goes")
	only := fs.String("only", "", "the one journey or fault to run")
	fs.Parse(os.Args[2:])
	if v := os.Getenv("VERIFY_STEP_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			fmt.Fprintln(os.Stderr, "VERIFY_STEP_TIMEOUT:", err)
			os.Exit(unverified)
		}
		stepTimeout = d
	}
	var code int
	switch os.Args[1] {
	case "run":
		code = verify(*product, *out, *only)
	case "doctor":
		code = doctor(*product, *out)
	case "faults":
		code = faultsMain(*product, *out, *only)
	default:
		code = unverified
	}
	os.Exit(code)
}

func status(err error) int {
	var r regression
	if errors.As(err, &r) {
		fmt.Println("REGRESSION", err)
		return regressed
	}
	fmt.Println("NOT VERIFIED", err)
	return unverified
}

// Evidence is the same, byte for byte, for the same inputs. What was verified
// is in versions.json.
type Evidence struct {
	Build    string   `json:"build"`
	Journeys []Result `json:"journeys"`
}

func writeJSON(path string, v any) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	e := json.NewEncoder(f)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(v); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func doctor(product, out string) int {
	b, err := prepare(product, out, nil)
	if err != nil {
		return status(err)
	}
	defer b.close()
	fmt.Println("ready: the tools are those of flake.lock, the pins match, and the plugin binary builds")
	return passed
}

func verify(product, out, only string) int {
	ev, err := check(product, out, only, nil)
	if err != nil {
		return status(err)
	}
	code := passed
	for _, r := range ev.Journeys {
		if r.OK {
			fmt.Printf("PASS %s (%d steps)\n", r.Journey, len(r.Steps))
			continue
		}
		code = regressed
		fmt.Printf("FAIL %s\n", r.Journey)
		b, _ := json.MarshalIndent(r.Failure, "     ", "  ")
		fmt.Printf("     %s\n", b)
		for _, l := range append(r.Log, r.Messages...) {
			fmt.Println("     |", l)
		}
	}
	return code
}

// check builds, runs the journeys and writes the evidence.
func check(product, out, only string, f *fault) (*Evidence, error) {
	b, err := prepare(product, out, f)
	if b != nil {
		defer b.close()
	}
	ev := &Evidence{Build: "ok", Journeys: []Result{}}
	if err != nil {
		var r regression
		if errors.As(err, &r) {
			ev.Build = err.Error()
			if werr := writeJSON(filepath.Join(out, "evidence.json"), ev); werr != nil {
				return nil, werr
			}
		}
		return nil, err
	}
	trace, err := os.Create(filepath.Join(out, "trace.log"))
	if err != nil {
		return nil, err
	}
	defer trace.Close()
	for _, jn := range journeys {
		if only != "" && jn.name != only {
			continue
		}
		start := time.Now()
		res, err := drive(jn, b, trace)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(trace, "== %s took %v\n", jn.name, time.Since(start))
		ev.Journeys = append(ev.Journeys, res)
	}
	if len(ev.Journeys) == 0 {
		return nil, fmt.Errorf("no journey %q", only)
	}
	return ev, writeJSON(filepath.Join(out, "evidence.json"), ev)
}
