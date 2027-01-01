package settings

import (
	"fmt"
	"strings"
)

// A setting that the page knows and the file does not have yet (the menu
// writes many only when they are changed on the radio) is shown with the
// value the programs use without it (Field.Default), and added when it is
// changed: as a line of its own at the end of its block, with the blocks
// that are missing, as yaml_set_sub() of linht-menu does. The rest of the
// file stays byte for byte.

// commentColumn is where the comments of settings.yaml begin
const commentColumn = 32

// indentOf is the indentation of a line, -1 for a blank one
func indentOf(line string) int {
	t := strings.TrimLeft(line, " ")
	if strings.TrimSpace(t) == "" {
		return -1
	}
	return len(line) - len(t)
}

// insert adds "key: text #comment" for path to data.
func insert(data []byte, path, text, comment string) ([]byte, error) {
	lines := strings.SplitAfter(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	parts := strings.Split(path, ".")
	// the block being searched: lines [start, end), its keys at indent ind
	start, end, parentInd := 0, len(lines), -1
	for depth, key := range parts {
		ind := -1
		for i := start; i < end; i++ {
			if n := indentOf(lines[i]); n >= 0 && !strings.HasPrefix(strings.TrimSpace(lines[i]), "#") {
				ind = n
				break
			}
		}
		if ind < 0 {
			ind = parentInd + 2
		}
		found := -1
		for i := start; i < end; i++ {
			if indentOf(lines[i]) == ind && strings.HasPrefix(lines[i][ind:], key+":") {
				found = i
				break
			}
		}
		if found >= 0 {
			if depth == len(parts)-1 {
				return nil, fmt.Errorf("%s is there already", path)
			}
			// the block of the key: up to the next line that is not deeper
			blockEnd := len(lines)
			for i := found + 1; i < end; i++ {
				if n := indentOf(lines[i]); n >= 0 && n <= ind {
					blockEnd = i
					break
				}
			}
			if blockEnd > end {
				blockEnd = end
			}
			start, end, parentInd = found+1, blockEnd, ind
			continue
		}
		// missing from here on: after the last line of the block that is
		// deeper than its key (a comment that begins the next section stays
		// where it is)
		at := start
		for i := start; i < end; i++ {
			if n := indentOf(lines[i]); n > parentInd {
				at = i + 1
			}
		}
		var add []string
		for d := depth; d < len(parts); d++ {
			pad := strings.Repeat(" ", ind+2*(d-depth))
			if d < len(parts)-1 {
				add = append(add, pad+parts[d]+":\n")
				continue
			}
			l := pad + parts[d] + ": " + text
			if comment != "" {
				if len(l) < commentColumn {
					l += strings.Repeat(" ", commentColumn-len(l))
				} else {
					l += " "
				}
				l += comment
			}
			add = append(add, l+"\n")
		}
		if at > 0 && !strings.HasSuffix(lines[at-1], "\n") {
			lines[at-1] += "\n"
		}
		out := append(append(append([]string{}, lines[:at]...), add...), lines[at:]...)
		return []byte(strings.Join(out, "")), nil
	}
	return nil, fmt.Errorf("%s is there already", path)
}

// insertComment is the comment of a new line: the values of a short choice,
// else the help of the field
func insertComment(f *Field) string {
	if len(f.Options) > 0 && len(f.Options) <= 8 {
		var v []string
		for _, o := range f.Options {
			v = append(v, o.Value)
		}
		return "#" + strings.Join(v, ", ")
	}
	if f.Help != "" {
		return "#" + f.Help
	}
	return ""
}
