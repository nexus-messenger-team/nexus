package main

import "testing"

func TestParseCommand(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr bool
	}{
		{name: "up", args: []string{"up"}, want: "up"},
		{name: "down", args: []string{"down"}, want: "down"},
		{name: "status", args: []string{"status"}, want: "status"},
		{name: "no arguments", wantErr: true},
		{name: "too many arguments", args: []string{"up", "down"}, wantErr: true},
		{name: "unknown command", args: []string{"reset"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCommand(tt.args)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseCommand(%v) error = %v, wantErr %v", tt.args, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("parseCommand(%v) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}
