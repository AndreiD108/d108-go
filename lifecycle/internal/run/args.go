package run

import "strings"

// Redacted replaces the value of a flag named in RedactFlags.
const Redacted = "redacted"

// CommandArgs returns a copy of args, the process's os.Args, for process.start: the value of
// each long flag in names becomes Redacted, as `--name value` or `--name=value`, wherever it
// stands. A value is the next argument whatever it starts with, as for a string flag.
func CommandArgs(args, names []string) []string {
	out := append([]string(nil), args...)
	for i := 1; i < len(out); i++ {
		for _, name := range names {
			flag := "--" + name
			if out[i] == flag && i+1 < len(out) {
				i++
				out[i] = Redacted
				break
			}
			if strings.HasPrefix(out[i], flag+"=") {
				out[i] = flag + "=" + Redacted
				break
			}
		}
	}
	return out
}
