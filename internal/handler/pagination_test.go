package handler

import (
	"net/http/httptest"
	"testing"
)

func TestPageParam(t *testing.T) {
	for url, want := range map[string]int{
		"/x":                  1,
		"/x?page=3":           3,
		"/x?page=0":           1,
		"/x?page=-4":          1,
		"/x?page=abc":         1,
		"/x?page=99999999999": maxPage,
	} {
		if got := PageParam(httptest.NewRequest("GET", url, nil)); got != want {
			t.Errorf("%s = %d, want %d", url, got, want)
		}
	}
}
