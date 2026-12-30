package main

import (
	"cmp"
	"slices"
)

// A Go program does not clear what it gives up. So where a table of math/rand's was,
// most of it may still be, with something new in the rest, and that is no generator any
// more. Go's runtime writes down of each part of its memory what it is for, and since
// version 1.22 each time in the same way: where it begins, how many pages it has, then
// how many things are in it, later whether it is used, how long each of them is and
// where they end. That tells what is one thing and what are two.
type goSpan struct {
	span
	each uint64 // how long each thing in it is, or 0 if it is a stack
}

const (
	goPage      = 8192
	goSpanWords = 12
	goMostPages = 1 << 32 / goPage // for one thing of 4 GB
	goInUse     = 1
	goIsStack   = 2
)

// goSpanAt is what this says of a part of the memory, if it is what the runtime wrote.
func goSpanAt(w []uint64) (s goSpan, ok bool) {
	from, pages := w[0], w[1]
	if from == 0 || from%goPage != 0 || pages == 0 || pages > goMostPages {
		return
	}
	count, state, each, limit := w[3]>>16&0xFFFF, w[9]>>24&0xFF, w[10], w[11]
	to := from + pages*goPage
	switch state {
	case goInUse:
		end := from + each*count
		if each == 0 || count == 0 || each > pages*goPage || end > to || limit != end && limit != to {
			return
		}
		return goSpan{span{from, end}, each}, true
	case goIsStack:
		return goSpan{span{from, to}, 0}, limit == to
	}
	return
}

// goSpans are in order, and none of them begins in another.
type goSpans []goSpan

func (all goSpans) sorted() goSpans {
	slices.SortFunc(all, func(a, b goSpan) int { return cmp.Compare(a.from, b.from) })
	return slices.Compact(all)
}

// apart is whether this lies in more than one thing, or in one and what is none. Then
// it is not what it looks like, and some of it is someone else's.
func (all goSpans) apart(part span) bool {
	i, _ := slices.BinarySearchFunc(all, part.from, func(s goSpan, at uint64) int {
		if s.to <= at {
			return -1
		}
		return 1
	})
	if i == len(all) || all[i].from >= part.to {
		return false // the runtime says nothing of it
	}
	s := all[i]
	if part.from < s.from || part.to > s.to {
		return true
	}
	return s.each > 0 && (part.from-s.from)/s.each != (part.to-1-s.from)/s.each
}
