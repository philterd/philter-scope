// Copyright 2026 Philterd, LLC.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"testing"

	"github.com/philterd/philterscope/internal/server"
)

func TestHostDefaultsToLocalhost(t *testing.T) {
	t.Setenv(server.HostEnv, "")

	cmd := newRootCmd()
	if err := cmd.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	if host != "127.0.0.1" {
		t.Errorf("default host = %q, want 127.0.0.1", host)
	}
}

func TestHostFromEnvironmentAndFlag(t *testing.T) {
	t.Setenv(server.HostEnv, "0.0.0.0")

	cmd := newRootCmd()
	if err := cmd.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	if host != "0.0.0.0" {
		t.Errorf("host with %s set = %q, want 0.0.0.0", server.HostEnv, host)
	}

	cmd = newRootCmd()
	if err := cmd.ParseFlags([]string{"--host", "::1"}); err != nil {
		t.Fatal(err)
	}
	if host != "::1" {
		t.Errorf("--host ::1 gave %q", host)
	}
}

func TestPrivacyMode(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		host  string
		token string
		want  bool
	}{
		{"local, no token", nil, "127.0.0.1", "", false},
		{"open, no token", nil, "0.0.0.0", "", true},
		{"open, with token", nil, "0.0.0.0", "s3cret", false},
		{"open, no token, turned off", []string{"--privacy=false"}, "0.0.0.0", "", false},
		{"local, turned on", []string{"--privacy"}, "127.0.0.1", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newRootCmd()
			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatal(err)
			}
			if got := privacyMode(cmd, server.AccessFor(tt.host, tt.token)); got != tt.want {
				t.Errorf("privacyMode = %v, want %v", got, tt.want)
			}
		})
	}
}
