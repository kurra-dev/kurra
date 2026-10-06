package composer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"
)

// FilterP2 removes from a p2 provider document every version hides reports
// true for. hides gets the version as the entry spells it and its release time
// (the later of "time" and "published-time", zero when neither parses).
//
// A minified list stores each entry after the first as a delta against the one
// before, so removing an entry would corrupt the deltas that follow. When
// anything is removed the document is expanded and written without the
// "minified" marker, which Composer accepts. With nothing hidden the original
// bytes come back and changed is false.
func FilterP2(body []byte, hides func(version string, releasedAt time.Time) bool) (out []byte, changed bool, err error) {
	var doc map[string]json.RawMessage
	if err := decodeP2(body, &doc); err != nil {
		return nil, false, err
	}
	var minified string
	if raw, ok := doc["minified"]; ok {
		if err := json.Unmarshal(raw, &minified); err != nil {
			return nil, false, err
		}
	}
	rawPkgs, ok := doc["packages"]
	if !ok {
		return nil, false, errors.New("composer: document has no packages")
	}
	var pkgs map[string]json.RawMessage
	if err := json.Unmarshal(rawPkgs, &pkgs); err != nil {
		// An empty packages list ([]) has nothing to filter.
		var empty []json.RawMessage
		if json.Unmarshal(rawPkgs, &empty) == nil && len(empty) == 0 {
			return body, false, nil
		}
		return nil, false, err
	}

	expanded := make(map[string][]map[string]any, len(pkgs))
	for name, raw := range pkgs {
		var versions []map[string]any
		if err := decodeP2(raw, &versions); err != nil {
			return nil, false, err
		}
		if minified != "" {
			versions = expandVersions(versions)
		}
		kept := make([]map[string]any, 0, len(versions))
		for _, v := range versions {
			version, _ := v["version"].(string)
			t, _ := releaseTime(v)
			if hides(version, t) {
				changed = true
				continue
			}
			kept = append(kept, v)
		}
		expanded[name] = kept
	}
	if !changed {
		return body, false, nil
	}

	outPkgs := make(map[string]any, len(expanded))
	for name, versions := range expanded {
		outPkgs[name] = versions
	}
	outDoc := make(map[string]any, len(doc))
	for k, v := range doc {
		outDoc[k] = v
	}
	delete(outDoc, "minified")
	outDoc["packages"] = outPkgs

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(outDoc); err != nil {
		return nil, false, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), true, nil
}

func decodeP2(body []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("composer: trailing data after JSON document")
	}
	return nil
}
