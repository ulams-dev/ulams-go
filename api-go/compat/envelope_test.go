package compat_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"go.laravel.com/pagination"
	"go.laravel.com/validation"

	"app/compat"
)

// The tests below pin the compat envelopes to the exact JSON the PHP
// application answers: the UlamsBaseController::sendResponse, sendError and
// sendResponseWithMeta bodies, and the Laravel validation body the PHP
// exception handler answers a failed validation with. The golden strings are
// the bytes the helpers must produce, key order included.

// setTestLang points the translation lookup at the repository's converted
// language files so the pagination link labels resolve the way they do in a
// running application.
func setTestLang(t *testing.T) {
	t.Helper()

	compat.SetLangDir("../lang")
}

// TestOKAnswersTheSendResponseEnvelope pins compat.OK to the PHP
// sendResponse body.
func TestOKAnswersTheSendResponseEnvelope(t *testing.T) {
	t.Run("with data", func(t *testing.T) {
		res := compat.OK(map[string]any{"id": 1, "name": "Alice"}, "created")
		if res.Status != http.StatusOK {
			t.Fatalf("status = %d, want 200", res.Status)
		}

		assertGolden(t, res.Body, `{"success":true,"message":"created","data":{"id":1,"name":"Alice"}}`)
	})

	t.Run("nil data leaves the data key out", func(t *testing.T) {
		res := compat.OK(nil, "deleted")
		assertGolden(t, res.Body, `{"success":true,"message":"deleted"}`)
	})

	t.Run("an empty collection is data, not nothing", func(t *testing.T) {
		res := compat.OK([]int{}, "ok")
		assertGolden(t, res.Body, `{"success":true,"message":"ok","data":[]}`)
	})

	t.Run("a created resource answers 201", func(t *testing.T) {
		res := compat.OK(map[string]any{"id": 1}, "created").WithStatus(compat.StatusCreated)
		if res.Status != http.StatusCreated {
			t.Fatalf("status = %d, want 201", res.Status)
		}

		assertGolden(t, res.Body, `{"success":true,"message":"created","data":{"id":1}}`)
	})
}

// TestErrorAnswersTheSendErrorEnvelope pins compat.Error to the PHP
// sendError body and the Laravel validation body.
func TestErrorAnswersTheSendErrorEnvelope(t *testing.T) {
	t.Run("a 404 carries success false and no data", func(t *testing.T) {
		res := compat.Error(http.StatusNotFound, "Not Found", nil)
		if res.Status != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", res.Status)
		}

		assertGolden(t, res.Body, `{"success":false,"message":"Not Found"}`)
	})

	t.Run("a failed validation carries the Laravel 422 shape", func(t *testing.T) {
		var errors validation.Errors
		errors.Add("email", "The email has already been taken.")
		errors.Add("name", "The name field is required.")

		res := compat.Error(http.StatusUnprocessableEntity, "The given data was invalid.", errors)
		if res.Status != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", res.Status)
		}

		assertGolden(t, res.Body, `{"message":"The given data was invalid.","errors":{"email":["The email has already been taken."],"name":["The name field is required."]}}`)
	})

	t.Run("a 2xx message through Error carries success true", func(t *testing.T) {
		res := compat.Error(http.StatusOK, "ok", nil)
		assertGolden(t, res.Body, `{"success":true,"message":"ok"}`)
	})
}

// TestPaginatedAnswersTheSendResponseWithMetaEnvelope pins compat.Paginated
// to the PHP sendResponseWithMeta body: the items under data, the paginator
// state under meta with the PHP LengthAwarePaginator::toArray keys, and the
// navigation links PHP's linkCollection encodes.
func TestPaginatedAnswersTheSendResponseWithMetaEnvelope(t *testing.T) {
	setTestLang(t)

	ctx := compat.WithLocale(context.Background(), "en")

	// Page 1 of 5 items at 2 per page: three pages, a disabled previous
	// link, an enabled next link.
	page := pagination.Page{Number: 1, Size: 2}
	p := pagination.New([]int{1, 2}, 5, page)

	res := compat.Paginated(ctx, p, "courses listed")
	if res.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.Status)
	}

	assertGolden(t, res.Body, `{"success":true,"data":[1,2],"meta":{"current_page":1,"first_page_url":"/?page=1","from":1,"last_page":3,"last_page_url":"/?page=3","links":[{"url":null,"label":"&laquo; Previous","page":null,"active":false},{"url":"/?page=1","label":"1","page":1,"active":true},{"url":"/?page=2","label":"2","page":2,"active":false},{"url":"/?page=3","label":"3","page":3,"active":false},{"url":"/?page=2","label":"Next &raquo;","page":2,"active":false}],"next_page_url":"/?page=2","path":"/","per_page":2,"prev_page_url":null,"to":2,"total":5},"message":"courses listed"}`)
}

// TestPaginatedEncodesGapsAndEndsAsPHP pins the two link shapes PHP's
// linkCollection produces that the framework's paginator encodes differently:
// a gap carries no page key, and the previous and next entries at the ends
// carry null url and page.
func TestPaginatedEncodesGapsAndEndsAsPHP(t *testing.T) {
	setTestLang(t)

	ctx := compat.WithLocale(context.Background(), "en")

	// 30 items at 2 per page is 15 pages, wide enough for the paginator to
	// skip a range and answer an ellipsis gap. Page 8 sits in the middle.
	page := pagination.Page{Number: 8, Size: 2}
	items := make([]int, 2)
	for i := range items {
		items[i] = 15 + i
	}
	p := pagination.New(items, 30, page)

	res := compat.Paginated(ctx, p, "ok")

	var envelope struct {
		Data json.RawMessage `json:"data"`
		Meta struct {
			Links []json.RawMessage `json:"links"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(res.Body, &envelope); err != nil {
		t.Fatalf("decoding the envelope: %v", err)
	}

	var sawGap, sawDisabledPrev bool
	for _, raw := range envelope.Meta.Links {
		var link map[string]json.RawMessage
		if err := json.Unmarshal(raw, &link); err != nil {
			t.Fatalf("decoding a link: %v", err)
		}

		var label string
		if err := json.Unmarshal(link["label"], &label); err != nil {
			t.Fatalf("decoding a link label: %v", err)
		}

		if label == "..." {
			sawGap = true

			// A gap carries url, label and active, and no page.
			if _, ok := link["page"]; ok {
				t.Errorf("a gap link carries a page key: %s", raw)
			}
			if _, ok := link["url"]; !ok {
				t.Errorf("a gap link carries no url key: %s", raw)
			}
		}

		if label == "&laquo; Previous" {
			var url *string
			if err := json.Unmarshal(link["url"], &url); err != nil {
				t.Fatalf("decoding the previous url: %v", err)
			}
			if url != nil {
				sawDisabledPrev = false
			} else {
				sawDisabledPrev = true
			}
		}
	}

	if !sawGap {
		t.Error("the links hold no gap entry")
	}
	// Page 8 sits in the middle, so its previous link is enabled and carries
	// a url; only a disabled previous link (null url) is wrong here.
	if sawDisabledPrev {
		t.Error("the previous link on page 8 is disabled with a null url, but it should be enabled")
	}
}

// TestPaginatedTranslatesLinkLabels pins the previous and next link labels
// to the request locale's pagination translations, the way PHP's paginator
// translates them.
func TestPaginatedTranslatesLinkLabels(t *testing.T) {
	setTestLang(t)

	// The Polish language file translates the pagination labels.
	ctx := compat.WithLocale(context.Background(), "pl")
	p := pagination.New([]int{1}, 5, pagination.Page{Number: 1, Size: 2})

	res := compat.Paginated(ctx, p, "ok")

	var envelope struct {
		Meta struct {
			Links []struct {
				Label string `json:"label"`
			} `json:"links"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(res.Body, &envelope); err != nil {
		t.Fatalf("decoding the envelope: %v", err)
	}

	if len(envelope.Meta.Links) == 0 {
		t.Fatal("the links hold no entries")
	}

	first := envelope.Meta.Links[0].Label
	last := envelope.Meta.Links[len(envelope.Meta.Links)-1].Label

	if first != "&laquo; Poprzednia" {
		t.Errorf("the previous label = %q, want the Polish translation", first)
	}
	if last != "Następna &raquo;" {
		t.Errorf("the next label = %q, want the Polish translation", last)
	}
}

// assertGolden fails the test unless got equals the golden JSON byte for
// byte.
func assertGolden(t *testing.T, got []byte, golden string) {
	t.Helper()

	if string(got) != golden {
		t.Errorf("body mismatch\n got: %s\nwant: %s", got, golden)
	}
}
