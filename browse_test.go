package main

import "testing"

func TestBrowseOpensNothingButTheApp(t *testing.T) {
	for _, address := range []string{"", "file:///etc/hosts", "https://blog.example/", "http://localhost:1/", "-a Calculator", "http://127.0.0.1.example/"} {
		if err := browse(t.Context(), address); err == nil {
			t.Errorf("%q was opened", address)
		}
	}
}
