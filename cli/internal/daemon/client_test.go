package daemon

import (
	"reflect"
	"testing"
)

func TestDaemonSpawnEnvDefaultEmptyKeepsAll(t *testing.T) {
	in := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/tmp/home",
		"ESP32AGENT_HOME=/tmp/agent",
		"CUSTOM_SESSION_ID=abc123",
		"PARENT_TOKEN=secret",
	}
	orig := append([]string(nil), in...)
	for _, spec := range []string{"", "   ", " , , "} {
		got := daemonSpawnEnv(in, spec)
		if got == nil {
			t.Fatalf("spec %q returned nil slice", spec)
		}
		if !reflect.DeepEqual(got, orig) {
			t.Fatalf("spec %q: got %v, want %v", spec, got, orig)
		}
	}
	if !reflect.DeepEqual(in, orig) {
		t.Fatalf("input slice mutated: %v", in)
	}
}

func TestDaemonSpawnEnvStripsPrefixesAndExactNames(t *testing.T) {
	in := []string{
		"PATH=/usr/bin:/bin",
		"ESP32AGENT_HOME=/tmp/agent",
		"CUSTOM_SESSION_ID=sess-1",
		"custom_session_mode=interactive",
		"CUSTOM_SESSION=keep-without-underscore",
		"OTHER_CUSTOM_SESSION_ID=keep-non-prefix",
		"PARENT_TOKEN=tok-1",
		"parent_token=tok-lower",
		"PARENT_TOKEN_BACKUP=keep-longer-name",
	}
	orig := append([]string(nil), in...)
	got := daemonSpawnEnv(in, " CUSTOM_SESSION_ , , parent_token ")
	want := []string{
		"PATH=/usr/bin:/bin",
		"ESP32AGENT_HOME=/tmp/agent",
		"CUSTOM_SESSION=keep-without-underscore",
		"OTHER_CUSTOM_SESSION_ID=keep-non-prefix",
		"PARENT_TOKEN_BACKUP=keep-longer-name",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if !reflect.DeepEqual(in, orig) {
		t.Fatalf("input slice mutated: %v", in)
	}
}

func TestDaemonSpawnEnvReturnsNonNilWhenAllStripped(t *testing.T) {
	in := []string{"CUSTOM_SESSION_ID=1", "PARENT_TOKEN=2"}
	got := daemonSpawnEnv(in, "CUSTOM_SESSION_,PARENT_TOKEN")
	if got == nil {
		t.Fatal("expected non-nil empty slice so exec.Cmd does not inherit parent env")
	}
	if len(got) != 0 {
		t.Fatalf("expected empty slice, got %v", got)
	}
}
