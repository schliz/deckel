package handler

// Shared paging for the transaction list views. Offsets have to be computed
// before the total row count is known, so the page number is resolved by the
// helpers below rather than by each handler — the earlier hand-rolled copies
// had drifted apart on whether the page was clamped before or after the query.

import (
	"net/http"
	"strconv"
)

// maxPage bounds a requested page number. Without it, a page large enough to
// overflow (page-1)*limit yields a negative OFFSET, which Postgres rejects
// with an error instead of returning an empty page.
const maxPage = 1_000_000

// Pagination is the resolved paging state of a list view: the page actually
// rendered (clamped into range) and the number of pages available.
type Pagination struct {
	Page       int
	TotalPages int
}

// ShowCarryover reports whether the synthetic "Anfangsbestand" row belongs on
// the current page. Transactions are listed newest-first, so the balance
// carried over from anonymized rows belongs on the oldest page — and only if
// there is anything to carry over. Page is clamped to the last page, so the
// comparison also holds for an empty list (page 1 of 0).
func (p Pagination) ShowCarryover(carryover int64) bool {
	return carryover != 0 && p.Page >= p.TotalPages
}

// PageParam reads the "page" query param, defaulting to 1.
func PageParam(r *http.Request) int {
	page := 1
	if p := r.URL.Query().Get("page"); p != "" {
		if parsed, err := strconv.Atoi(p); err == nil && parsed > 0 {
			page = min(parsed, maxPage)
		}
	}
	return page
}

// ListPage runs list for the requested page and returns its rows together with
// the resolved paging state. If the requested page lies past the end of the
// result set, list is run a second time for the last page: rendering an empty
// page would contradict the pagination control shown next to it, and on the
// per-user view it would leave the "Anfangsbestand" row standing alone as if
// it were the user's entire history.
func ListPage[T any](limit, page int, list func(limit, offset int) ([]T, int, error)) ([]T, Pagination, error) {
	if limit < 1 {
		limit = 1
	}

	rows, total, err := list(limit, (page-1)*limit)
	if err != nil {
		return nil, Pagination{}, err
	}

	totalPages := 0
	if total > 0 {
		totalPages = (total + limit - 1) / limit
	}

	if page > totalPages {
		page = max(totalPages, 1)
		if totalPages > 0 {
			rows, _, err = list(limit, (page-1)*limit)
			if err != nil {
				return nil, Pagination{}, err
			}
		}
	}

	return rows, Pagination{Page: page, TotalPages: totalPages}, nil
}
