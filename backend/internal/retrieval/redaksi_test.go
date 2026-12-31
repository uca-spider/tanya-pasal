package retrieval

import "testing"

func TestRedaksiURL(t *testing.T) {
	tests := []struct {
		nama  string
		raw   string
		ingin string
	}{
		{"tanpa query", "http://localhost:8080/embed", "http://localhost:8080/embed"},
		{"dengan key", "https://model.example/embed?key=rahasia", "https://model.example/embed"},
		{"kredensial dan fragmen", "https://user:pass@model.example/rerank?key=x#bagian", "https://model.example/rerank"},
		{"tidak sah", "://bukan-url?key=rahasia", "://bukan-url"},
		{"kosong", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.nama, func(t *testing.T) {
			if got := RedaksiURL(tt.raw); got != tt.ingin {
				t.Errorf("RedaksiURL(%q) = %q, mau %q", tt.raw, got, tt.ingin)
			}
		})
	}
}
