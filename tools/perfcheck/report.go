package main

import (
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
)

// failed reports whether a check of correctness failed.
func (c *checker) failed() bool {
	return c.requestFailures.Load() > 0 || c.serverErrors.Load() > 0 || c.mismatches.Load() > 0 || c.leakFailed
}

// report writes the results and the checks as a table of two columns.
func (c *checker) report(w io.Writer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "MEASUREMENT\tVALUE")
	for _, r := range c.results {
		fmt.Fprintf(tw, "%s\t%s\n", r.name, r.value)
	}
	leak := c.leak
	if leak == "" {
		leak = "not checked (no parallel downloads)"
	}
	outcome := "passed"
	if c.failed() {
		outcome = "failed"
	}
	for _, r := range []result{
		{"failed requests", strconv.FormatInt(c.requestFailures.Load(), 10)},
		{"5xx answers", strconv.FormatInt(c.serverErrors.Load(), 10)},
		{"downloads that differ", strconv.FormatInt(c.mismatches.Load(), 10)},
		{"goroutines of the server", leak},
		{"checks", outcome},
	} {
		fmt.Fprintf(tw, "%s\t%s\n", r.name, r.value)
	}
	tw.Flush()
}
