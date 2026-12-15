package cli

import (
	"fmt"
	"io/fs"
	"strings"

	"secure_hands/app/modules"
)

// licenseFiles maps the values of --file to the names in modules.LegalFS.
var licenseFiles = map[string]string{
	"license":     "LICENSE",
	"notice":      "NOTICE",
	"third-party": "THIRD_PARTY_LICENSES.txt",
}

// LicensesCmd prints the license of this software, its NOTICE and the
// licenses of the third-party software it includes.
type LicensesCmd struct {
	File string `help:"Print only one text: license, notice or third-party" enum:"license,notice,third-party," default:"" placeholder:"NAME"`
}

// licenseText is one license text in the --json output.
type licenseText struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// Run prints the selected texts in order, separated by a blank line. With
// --json it prints an array of {name, content}.
func (c *LicensesCmd) Run(env *Env) error {
	if modules.LegalFS == nil {
		return modules.NewExitError(modules.ExitGeneral, "the license texts are not included in this executable")
	}
	names := modules.LegalFiles
	if c.File != "" {
		names = []string{licenseFiles[c.File]}
	}
	texts := make([]licenseText, 0, len(names))
	for _, name := range names {
		b, err := fs.ReadFile(modules.LegalFS, name)
		if err != nil {
			return modules.NewExitErrorf(modules.ExitGeneral, "cannot read %s: %v", name, err)
		}
		texts = append(texts, licenseText{Name: name, Content: string(b)})
	}
	if env.Mode == modules.OutputJSON {
		return env.JSON(texts)
	}
	for i, t := range texts {
		if i > 0 {
			fmt.Fprintln(env.Stdout)
		}
		fmt.Fprint(env.Stdout, t.Content)
		if !strings.HasSuffix(t.Content, "\n") {
			fmt.Fprintln(env.Stdout)
		}
	}
	return nil
}
