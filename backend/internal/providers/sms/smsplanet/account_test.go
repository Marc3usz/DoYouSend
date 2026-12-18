package smsplanet

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestAccountCalls(t *testing.T) {
	ctx := context.Background()

	t.Run("balance", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/getBalance" {
				t.Errorf("path %s", r.URL.Path)
			}
			_, _ = io.WriteString(w, `{"balance":251.5}`)
		})
		if b, err := c.Balance(ctx); err != nil || b != 251.5 {
			t.Errorf("Balance = %v, %v", b, err)
		}
	})

	t.Run("sender fields as string", func(t *testing.T) {
		var product string
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			product = r.PostForm.Get("product")
			_, _ = io.WriteString(w, `{"senderFields":"48500100199, 48500100198,"}`)
		})
		got, err := c.SenderFields(ctx, Product2WAY)
		if err != nil || len(got) != 2 || got[0] != "48500100199" || got[1] != "48500100198" || product != "2WAY" {
			t.Errorf("SenderFields = %v, %v (product %q)", got, err, product)
		}
	})

	t.Run("sender fields as list", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"senderFields":["TEST","Szkola"]}`)
		})
		got, err := c.SenderFields(ctx, ProductSMS)
		if err != nil || len(got) != 2 {
			t.Errorf("SenderFields = %v, %v", got, err)
		}
	})

	t.Run("parts count", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Query().Get("content") != "zażółć" {
				t.Errorf("request %s %s", r.Method, r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, "3\n")
		})
		if n, err := c.PartsCount(ctx, "zażółć"); err != nil || n != 3 {
			t.Errorf("PartsCount = %d, %v", n, err)
		}
	})

	t.Run("blacklist", func(t *testing.T) {
		var paths []string
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			paths = append(paths, r.URL.Path+" "+r.PostForm.Get("msisdn"))
			_, _ = io.WriteString(w, `{"result":"OK"}`)
		})
		if err := c.BlacklistAdd(ctx, numA); err != nil {
			t.Fatal(err)
		}
		if err := c.BlacklistRemove(ctx, numA); err != nil {
			t.Fatal(err)
		}
		if len(paths) != 2 || paths[0] != "/blacklist/add "+numA || paths[1] != "/blacklist/remove "+numA {
			t.Errorf("paths = %q", paths)
		}
	})

	t.Run("result not OK", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"result":"FAIL"}`)
		})
		if err := c.BlacklistAdd(ctx, numA); err == nil {
			t.Error("FAIL accepted")
		}
	})
}
