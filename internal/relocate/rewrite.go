package relocate

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
)

func rewriteTranscript(data []byte, from, to string) []byte {
	var out bytes.Buffer
	out.Grow(len(data))
	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		out.Write(rewriteCwd(line, from, to))
	}
	return out.Bytes()
}

func rewriteCwd(line []byte, from, to string) []byte {
	if !bytes.Contains(line, []byte(`"cwd"`)) {
		return line
	}
	start, end, ok := topLevelCwd(line)
	if !ok {
		return line
	}
	var cwd string
	if json.Unmarshal(line[start:end], &cwd) != nil {
		return line
	}
	moved, ok := rebase(cwd, from, to)
	if !ok {
		return line
	}
	return bytes.Join([][]byte{line[:start], encodeString(moved), line[end:]}, nil)
}

func topLevelCwd(line []byte) (start, end int, found bool) {
	if !json.Valid(line) {
		return 0, 0, false
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return 0, 0, false
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return 0, 0, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return 0, 0, false
		}
		if key == "cwd" {
			end := int(dec.InputOffset())
			return end - len(value), end, true
		}
	}
	return 0, 0, false
}

func rebase(cwd, from, to string) (string, bool) {
	from = strings.TrimRight(from, `/\`)
	rest, ok := strings.CutPrefix(cwd, from)
	if !ok || (rest != "" && !strings.ContainsAny(rest[:1], `/\`)) {
		return "", false
	}
	separator := string(os.PathSeparator)
	return to + strings.NewReplacer("/", separator, `\`, separator).Replace(strings.TrimRight(rest, `/\`)), true
}

func encodeString(s string) []byte {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
}
