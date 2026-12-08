//go:build linux

package main

import "testing"

func TestLinuxProcStateFromStatParsesLastParen(t *testing.T) {
	tests := []struct {
		name   string
		stat   string
		want   byte
		wantOK bool
	}{
		{
			name:   "simple running process",
			stat:   "123 (sh) S 1 2 3",
			want:   'S',
			wantOK: true,
		},
		{
			name:   "zombie process",
			stat:   "124 (sleep) Z 1 2 3",
			want:   'Z',
			wantOK: true,
		},
		{
			name:   "process name contains right paren",
			stat:   "125 (name with ) inside) R 1 2 3",
			want:   'R',
			wantOK: true,
		},
		{
			name:   "missing comm terminator",
			stat:   "126 name S 1 2 3",
			wantOK: false,
		},
		{
			name:   "truncated after comm",
			stat:   "127 (sh) ",
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := linuxProcStateFromStat(tt.stat)
			if ok != tt.wantOK || got != tt.want {
				t.Fatalf("linuxProcStateFromStat(%q) = (%q, %v), want (%q, %v)", tt.stat, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
