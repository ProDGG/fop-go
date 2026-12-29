package fo

import (
	"strconv"
	"strings"
)

// spaces reads space-before/space-after of n. As in FOP (foproperties.xml,
// <corresponding use-if-specified>), margin-top/margin-bottom act as the space
// when the space property is not specified, with conditionality "retain".
func (lc *lctx) spaces(n *Node, name string) *spacev {
	get := func(key string, pct float64) (int, bool) {
		if v, ok := n.Props[key]; ok {
			if r, ok := lc.e.parseLength(n, firstToken(v), pct); ok {
				return mpt(r), true
			}
		}
		return 0, false
	}
	base, set := get(name, 0)
	lo, okMin := get(name+".minimum", 0)
	opt, okOpt := get(name+".optimum", 0)
	hi, okMax := get(name+".maximum", 0)
	if !set && !okMin && !okOpt && !okMax {
		margin := "margin-top"
		if name == "space-after" {
			margin = "margin-bottom"
		}
		if v, ok := get(margin, lc.contentW()); ok {
			return &spacev{len: fixedMom(v)}
		}
		return nil
	}
	if set {
		if !okMin {
			lo, okMin = base, true
		}
		if !okOpt {
			opt, okOpt = base, true
		}
		if !okMax {
			hi, okMax = base, true
		}
	}
	// LengthRangeProperty.consistent
	if lo > hi {
		if okMin {
			hi = lo
		} else {
			lo = hi
		}
	}
	if opt > hi {
		if okOpt && !okMax {
			hi = opt
		} else {
			opt = hi
		}
	} else if opt < lo {
		if okMin {
			opt = lo
		} else {
			lo = opt
		}
	}
	s := &spacev{len: mom{lo, opt, hi}, cond: n.Props[name+".conditionality"] != "retain"}
	switch p := strings.TrimSpace(n.Props[name+".precedence"]); p {
	case "":
	case "force":
		s.force = true
	default:
		if k, err := strconv.Atoi(p); err == nil {
			s.prec = k
		}
	}
	return s
}
