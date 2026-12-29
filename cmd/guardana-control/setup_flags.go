package main

import (
	"errors"
	"flag"
	"strings"
)

// errNotAFlag stands for every refusal of the flag package that may repeat
// more of an argument than a flag's name.
var errNotAFlag = errors.New("an argument is not spelled as a flag is")

// parseSetup parses a setup command's arguments. The flag package's own refusal
// of a value repeats it, and it may be a credential given in the wrong place,
// so this one names the flag alone.
func parseSetup(flags *flag.FlagSet, args []string) error {
	var refused error
	flags.VisitAll(func(f *flag.Flag) { f.Value = namedValue{Value: f.Value, name: f.Name, refused: &refused} })
	// The package's own usage text asks a flag's type for its zero value, which
	// a named one has not.
	flags.Usage = func() {}
	err := flags.Parse(args)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	if refused != nil {
		return refused
	}
	for _, namesOnly := range []string{"flag provided but not defined: -", "flag needs an argument: -"} {
		if strings.HasPrefix(err.Error(), namesOnly) {
			return err
		}
	}
	return errNotAFlag
}

// namedValue is a flag's value that keeps, of a refusal, words that hold
// nothing of what was refused.
type namedValue struct {
	flag.Value
	name    string
	refused *error
}

// IsBoolFlag reports whether the flag is a switch, as the flag package asks.
func (v namedValue) IsBoolFlag() bool {
	b, is := v.Value.(interface{ IsBoolFlag() bool })
	return is && b.IsBoolFlag()
}

func (v namedValue) Set(s string) error {
	err := v.Value.Set(s)
	if err == nil {
		return nil
	}
	why := " does not take the value it is given"
	if _, once := v.Value.(*onceString); once {
		why = " is given twice"
	} else if v.IsBoolFlag() {
		why = " is a switch and takes no value"
	}
	*v.refused = errors.New("--" + v.name + why)
	return err
}
