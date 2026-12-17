package api

import "testing"

func TestIPAllowed(t *testing.T) {
	list := "203.0.113.10, 10.0.0.0/8 ,::1"
	for ip, ok := range map[string]bool{"203.0.113.10": true, "10.2.3.4": true, "::1": true, "192.168.1.1": false, "bogus": false} {
		if ipAllowed(ip, list) != ok {
			t.Errorf("%s: want %v", ip, ok)
		}
	}
}

func TestValidateSetting(t *testing.T) {
	cases := map[[2]string]bool{
		{"primary_color", "#6162b4"}: true, {"primary_color", "red"}: false,
		{"entry_path", ""}: true, {"entry_path", "abc123"}: true, {"entry_path", "api"}: false, {"entry_path", "../x"}: false,
		{"ip_whitelist", "10.0.0.0/8,1.2.3.4"}: true, {"ip_whitelist", "nope"}: false,
		{"session_hours", "0"}: false, {"session_hours", "24"}: true,
		{"panel_name", "<script>"}: false, {"panel_name", "My Panel"}: true, {"panel_name", ""}: true, {"unknown", "x"}: false,
		{"runtime_php", ""}: true, {"runtime_php", "8.1"}: true, {"runtime_php", "7.4"}: false, {"runtime_nodejs", "22"}: true,
		{"runtime_go", "1.26"}: true, {"runtime_python", "3.12; id"}: false, {"runtime_ruby", "3.3"}: false,
	}
	for kv, ok := range cases {
		if validateSetting(kv[0], kv[1]) != ok {
			t.Errorf("%v: want %v", kv, ok)
		}
	}
}
