package mavenpackage

import (
	"strings"
	"unicode"
)

// CompareVersions orders two Maven versions the way Maven's
// ComparableVersion does (https://maven.apache.org/pom.html#version-order-specification):
// "1.0" and "1.0.0" are equal, "1.0-alpha" < "1.0-SNAPSHOT" < "1.0" < "1.0-sp1",
// and numbers compare as numbers. It orders the versions in generated
// maven-metadata.xml; two versions that compare equal are still different
// versions, because layout paths carry the literal string.
func CompareVersions(a, b string) int {
	return parseComparable(a).compare(parseComparable(b))
}

// The items follow Maven's own representation: a version is a nested list of
// numbers and string qualifiers, and a hyphen (or a switch between digits and
// letters) starts a sublist.
type cvItem interface {
	// compare returns the order against other, which is nil when the other
	// side ran out of items.
	compare(other cvItem) int
	isNull() bool
}

type cvInt struct{ digits string } // no leading zeros, "0" for zero

type cvString struct{ value string }

type cvList struct{ items []cvItem }

var cvQualifiers = []string{"alpha", "beta", "milestone", "rc", "snapshot", "", "sp"}

const cvReleaseIndex = "5" // index of "" in cvQualifiers

func newCVString(value string, followedByDigit bool) cvString {
	if followedByDigit && len(value) == 1 {
		switch value[0] {
		case 'a':
			value = "alpha"
		case 'b':
			value = "beta"
		case 'm':
			value = "milestone"
		}
	}
	switch value {
	case "ga", "final", "release":
		value = ""
	case "cr":
		value = "rc"
	}
	return cvString{value: value}
}

// comparable maps a qualifier to a string that sorts in Maven's order:
// known qualifiers by their index, unknown ones after them alphabetically.
func (s cvString) comparable() string {
	for i, q := range cvQualifiers {
		if q == s.value {
			return string(rune('0' + i))
		}
	}
	return "7-" + s.value
}

func (s cvString) isNull() bool { return s.comparable() == cvReleaseIndex }

func (s cvString) compare(other cvItem) int {
	switch o := other.(type) {
	case nil:
		return strings.Compare(s.comparable(), cvReleaseIndex)
	case cvInt:
		return -1
	case cvString:
		return strings.Compare(s.comparable(), o.comparable())
	case *cvList:
		return -1
	}
	return 0
}

func (n cvInt) isNull() bool { return n.digits == "0" }

func (n cvInt) compare(other cvItem) int {
	switch o := other.(type) {
	case nil:
		if n.isNull() {
			return 0
		}
		return 1
	case cvInt:
		if len(n.digits) != len(o.digits) {
			if len(n.digits) < len(o.digits) {
				return -1
			}
			return 1
		}
		return strings.Compare(n.digits, o.digits)
	case cvString:
		return 1
	case *cvList:
		return 1
	}
	return 0
}

func (l *cvList) isNull() bool { return len(l.items) == 0 }

func (l *cvList) compare(other cvItem) int {
	switch o := other.(type) {
	case nil:
		for _, it := range l.items {
			if c := it.compare(nil); c != 0 {
				return c
			}
		}
		return 0
	case cvInt:
		return -1
	case cvString:
		return 1
	case *cvList:
		for i := 0; i < len(l.items) || i < len(o.items); i++ {
			var left, right cvItem
			if i < len(l.items) {
				left = l.items[i]
			}
			if i < len(o.items) {
				right = o.items[i]
			}
			var c int
			switch {
			case left == nil && right == nil:
				c = 0
			case left == nil:
				c = -right.compare(nil)
			default:
				c = left.compare(right)
			}
			if c != 0 {
				return c
			}
		}
		return 0
	}
	return 0
}

// normalize drops trailing null items (0, "" and empty lists), so 1.0 equals 1.
func (l *cvList) normalize() {
	for i := len(l.items) - 1; i >= 0; i-- {
		last := l.items[i]
		if last.isNull() {
			l.items = append(l.items[:i], l.items[i+1:]...)
		} else if _, isList := last.(*cvList); !isList {
			break
		}
	}
}

func parseCVItem(isDigit bool, buf string) cvItem {
	if isDigit {
		trimmed := strings.TrimLeft(buf, "0")
		if trimmed == "" {
			trimmed = "0"
		}
		return cvInt{digits: trimmed}
	}
	return newCVString(buf, false)
}

func parseComparable(version string) *cvList {
	version = strings.ToLower(version)
	root := &cvList{}
	list := root
	stack := []*cvList{root}
	push := func() {
		next := &cvList{}
		list.items = append(list.items, next)
		list = next
		stack = append(stack, list)
	}

	isDigit := false
	start := 0
	for i, c := range version {
		switch {
		case c == '.':
			if i == start {
				list.items = append(list.items, cvInt{digits: "0"})
			} else {
				list.items = append(list.items, parseCVItem(isDigit, version[start:i]))
			}
			start = i + 1
		case c == '-':
			if i == start {
				list.items = append(list.items, cvInt{digits: "0"})
			} else {
				list.items = append(list.items, parseCVItem(isDigit, version[start:i]))
			}
			start = i + 1
			push()
		case unicode.IsDigit(c):
			if !isDigit && i > start {
				// 1.0.0.X1 < 1.0.0-X2: treat .X as -X for any string qualifier X.
				if len(list.items) > 0 {
					push()
				}
				list.items = append(list.items, newCVString(version[start:i], true))
				start = i
				push()
			}
			isDigit = true
		default:
			if isDigit && i > start {
				list.items = append(list.items, parseCVItem(true, version[start:i]))
				start = i
				push()
			}
			isDigit = false
		}
	}
	if len(version) > start {
		if !isDigit && len(list.items) > 0 {
			push()
		}
		list.items = append(list.items, parseCVItem(isDigit, version[start:]))
	}
	for i := len(stack) - 1; i >= 0; i-- {
		stack[i].normalize()
	}
	return root
}
