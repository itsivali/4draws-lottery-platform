package slips

import (
	"bytes"
	"strconv"
)

// Page is one page of a slip PDF as Extract reads it: every string it draws, in order.
type Page struct {
	Number  int
	Strings []string
}

// Extract reads back a PDF written by Write: the strings each page draws, page by page. It reads only this package's
// own output (content streams tagged /FourDrawsPage), which is what checking a batch against its manifest needs.
func Extract(pdf []byte) ([]Page, error) {
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		return nil, ErrNotOurs
	}
	var pages []Page
	tag := []byte("<< /Length ")
	rest := pdf
	for {
		i := bytes.Index(rest, tag)
		if i < 0 {
			break
		}
		rest = rest[i+len(tag):]
		end := bytes.Index(rest, []byte(" >>\nstream\n"))
		if end < 0 {
			return nil, ErrNotOurs
		}
		dict := string(rest[:end])
		body := rest[end+len(" >>\nstream\n"):]
		sp := bytes.IndexByte([]byte(dict), ' ')
		lenField := dict
		if sp >= 0 {
			lenField = dict[:sp]
		}
		n, err := strconv.Atoi(lenField)
		if err != nil || n < 0 || n > len(body) {
			return nil, ErrNotOurs
		}
		content := body[:n]
		if !bytes.HasPrefix(body[n:], []byte("\nendstream\n")) {
			return nil, ErrNotOurs
		}
		rest = body[n:]
		const marker = "/FourDrawsPage "
		at := bytes.Index([]byte(dict), []byte(marker))
		if at < 0 {
			continue // the slip form: not a page
		}
		num, err := strconv.Atoi(dict[at+len(marker):])
		if err != nil || num != len(pages)+1 {
			return nil, ErrNotOurs
		}
		strs, err := literals(content)
		if err != nil {
			return nil, err
		}
		pages = append(pages, Page{Number: num, Strings: strs})
	}
	if len(pages) == 0 {
		return nil, ErrNotOurs
	}
	return pages, nil
}

// literals reads the literal strings of "(…) Tj" operators in a content stream.
func literals(content []byte) ([]string, error) {
	var out []string
	for i := 0; i < len(content); i++ {
		if content[i] != '(' {
			continue
		}
		var s []byte
		j := i + 1
		for ; j < len(content) && content[j] != ')'; j++ {
			if content[j] == '\\' && j+1 < len(content) {
				j++
			}
			s = append(s, content[j])
		}
		if j >= len(content) {
			return nil, ErrNotOurs
		}
		out = append(out, string(s))
		i = j
	}
	return out, nil
}

// EntryNumbers are the slip numbers a page draws: its strings of exactly width digits.
func EntryNumbers(p Page, width int) []int {
	var out []int
	for _, s := range p.Strings {
		if len(s) != width {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || s[0] == '+' || s[0] == '-' {
			continue
		}
		out = append(out, n)
	}
	return out
}

// Check reads a slip PDF back and confirms it holds exactly the batch: the cover, then each entry once, in order,
// PerPage to a page, on the expected number of pages, each slip page naming the draw and batch.
func Check(pdf []byte, b Batch) error {
	pages, err := Extract(pdf)
	if err != nil {
		return err
	}
	if len(pages) != Pages(len(b.Entries), b.PerPage) {
		return ErrBatch
	}
	if len(EntryNumbers(pages[0], b.Width)) != 0 {
		return ErrBatch
	}
	k := 0
	for _, p := range pages[1:] {
		nums := EntryNumbers(p, b.Width)
		if len(nums) == 0 || len(nums) > b.PerPage {
			return ErrBatch
		}
		head := "DRAW " + b.DrawReference + " | BATCH " + b.BatchReference + " |"
		found := false
		for _, s := range p.Strings {
			if bytes.Contains([]byte(s), []byte(head)) {
				found = true
			}
		}
		if !found {
			return ErrBatch
		}
		for _, n := range nums {
			if k >= len(b.Entries) || b.Entries[k] != n {
				return ErrBatch
			}
			k++
		}
	}
	if k != len(b.Entries) {
		return ErrBatch
	}
	return nil
}
