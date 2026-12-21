package librus

import (
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

var polishCollators = sync.Pool{
	New: func() any { return collate.New(language.Polish) },
}

func ComparePL(a, b string) int {
	if a == b {
		return 0
	}
	c := polishCollators.Get().(*collate.Collator)
	defer polishCollators.Put(c)
	return c.CompareString(a, b)
}
