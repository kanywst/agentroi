// Command genprices refreshes the embedded price snapshot
// (internal/pricing/prices.json) from LiteLLM.
//
//	go run ./tools/genprices                  # download from LiteLLM main
//	go run ./tools/genprices -in prices.json  # use a local copy
package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/kanywst/agentroi/internal/pricing"
)

func main() {
	in := flag.String("in", "", "local LiteLLM JSON (default: download)")
	out := flag.String("out", "internal/pricing/prices.json", "output path")
	flag.Parse()

	var r io.Reader
	if *in != "" {
		f, err := os.Open(*in)
		check(err)
		defer f.Close()
		r = f
	} else {
		resp, err := http.Get(pricing.LiteLLMURL)
		check(err)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			check(fmt.Errorf("%s: %s", pricing.LiteLLMURL, resp.Status))
		}
		r = resp.Body
	}
	b, n, err := pricing.Trim(r)
	check(err)
	check(os.WriteFile(*out, b, 0o644))
	fmt.Fprintf(os.Stderr, "wrote %d models to %s (%d bytes)\n", n, *out, len(b))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
