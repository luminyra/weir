// Package page holds the paging of the lists the application services
// return: a query for one page and the page with the cursor of the next.
package page

// Max caps the items of one page.
const Max = 500

// Query asks for one page of a list: at most Limit items, 50 when zero,
// after the cursor of the previous page, if any.
type Query struct {
	Limit int
	After string
}

// Page is one page of a list. Next, when not empty, fetches the next page.
type Page[T any] struct {
	Items []T
	Next  string
}

// Map returns a page of f applied to each item of p.
func Map[T, U any](p Page[T], f func(T) U) Page[U] {
	out := Page[U]{Items: make([]U, len(p.Items)), Next: p.Next}
	for i, item := range p.Items {
		out.Items[i] = f(item)
	}
	return out
}
