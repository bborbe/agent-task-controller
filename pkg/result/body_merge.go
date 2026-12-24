// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package result

import (
	"strings"
)

// bodySection is one markdown heading and the content that follows it.
type bodySection struct {
	heading string // the full heading line, e.g. "## Result\n" (line ending included)
	content string // everything after the heading line up to the next heading line or end of body
}

// splitBody splits a markdown body into a preamble (text before the first "## "
// heading line) and an ordered list of sections. A heading line is a line
// starting with the exact prefix "## " (hash-hash-space). A bare "---" line is
// never a heading. Both "\n" and "\r\n" line endings are tolerated: a trailing
// "\r" before "\n" is part of the terminator, so the heading name of the line
// "## Parked\r\n" is "## Parked". Returns ("", nil) for an empty body.
func splitBody(body string) (preamble string, sections []bodySection) {
	if body == "" {
		return "", nil
	}
	var preambleBuilder strings.Builder
	type sectionAcc struct {
		heading string
		content strings.Builder
	}
	var accs []sectionAcc
	current := -1
	for len(body) > 0 {
		var line string
		if idx := strings.IndexByte(body, '\n'); idx >= 0 {
			line = body[:idx+1]
			body = body[idx+1:]
		} else {
			line = body
			body = ""
		}
		if _, isHeading := headingName(line); isHeading {
			accs = append(accs, sectionAcc{heading: line})
			current = len(accs) - 1
			continue
		}
		if current < 0 {
			preambleBuilder.WriteString(line)
		} else {
			accs[current].content.WriteString(line)
		}
	}
	sections = make([]bodySection, 0, len(accs))
	for _, a := range accs {
		sections = append(sections, bodySection{heading: a.heading, content: a.content.String()})
	}
	return preambleBuilder.String(), sections
}

// headingName returns the heading name — the heading line with its terminator
// ("\n", "\r\n", or nothing) removed — and whether the line is a heading, i.e.
// starts with the exact prefix "## ".
func headingName(line string) (string, bool) {
	name := strings.TrimSuffix(line, "\r\n")
	name = strings.TrimSuffix(name, "\n")
	if !strings.HasPrefix(name, "## ") {
		return "", false
	}
	return name, true
}

// mergeBody merges the on-disk body with the incoming body by heading: an
// on-disk-only heading is preserved in place with its content, a heading
// present in both is replaced in place by the incoming content, a heading
// present only in the incoming body is appended after the last on-disk section,
// and the preamble follows the DB-4 rule (incoming preamble wins when it has
// text; otherwise the on-disk preamble is preserved). Preserved sections keep
// their original line endings verbatim.
func mergeBody(existingBody, incomingBody string) string {
	existingPreamble, existingSections := splitBody(existingBody)
	incomingPreamble, incomingSections := splitBody(incomingBody)

	incomingByName := make(map[string]bodySection, len(incomingSections))
	incomingOrder := make([]string, 0, len(incomingSections))
	for _, sec := range incomingSections {
		name, _ := headingName(sec.heading)
		if _, seen := incomingByName[name]; !seen {
			incomingOrder = append(incomingOrder, name)
		}
		incomingByName[name] = sec
	}

	// Preamble: incoming wins when it has any non-whitespace text; otherwise the
	// on-disk preamble is preserved (e.g. when the incoming body starts with a
	// heading and carries no preamble of its own).
	resultPreamble := existingPreamble
	if strings.TrimSpace(incomingPreamble) != "" {
		resultPreamble = incomingPreamble
	}

	existingNames := make(map[string]bool, len(existingSections))
	var out strings.Builder
	out.WriteString(resultPreamble)
	for _, sec := range existingSections {
		name, _ := headingName(sec.heading)
		existingNames[name] = true
		if incoming, ok := incomingByName[name]; ok {
			// Same-named heading: the fresh incoming content lands in place.
			out.WriteString(incoming.heading)
			out.WriteString(incoming.content)
		} else {
			// On-disk-only heading: preserved verbatim with its content.
			out.WriteString(sec.heading)
			out.WriteString(sec.content)
		}
	}
	// Append, in incoming order, every incoming section whose heading name was
	// not present among the existing sections.
	for _, name := range incomingOrder {
		if existingNames[name] {
			continue
		}
		sec := incomingByName[name]
		out.WriteString(sec.heading)
		out.WriteString(sec.content)
	}
	return out.String()
}
