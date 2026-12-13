package librus

import (
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// collate.Collator is not safe for concurrent use: CompareString mutates
// its internal iterators. A pool reuses instances without sharing one
// across goroutines at the same time.
var polishCollators = sync.Pool{
	New: func() any { return collate.New(language.Polish) },
}

// ComparePL compares two strings in Polish collation order.
func ComparePL(a, b string) int {
	if a == b {
		return 0
	}
	c := polishCollators.Get().(*collate.Collator)
	defer polishCollators.Put(c)
	return c.CompareString(a, b)
}
