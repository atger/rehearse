package config

import "testing"

func from(env map[string]string) Config {
	return FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

func TestDefaults(t *testing.T) {
	c := from(nil)
	if c.Addr != "127.0.0.1:8080" || c.DataDir != "./data" || c.ClaudeModel != DefaultClaudeModel {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestTrimsTrailingSlash(t *testing.T) {
	c := from(map[string]string{"MODEL_BASE_URL": "http://vllm:8000/v1/"})
	if c.ModelBaseURL != "http://vllm:8000/v1" {
		t.Fatalf("ModelBaseURL = %q", c.ModelBaseURL)
	}
}

func TestValidateExposure(t *testing.T) {
	tests := []struct {
		env     map[string]string
		wantErr bool
	}{
		{map[string]string{}, false},
		{map[string]string{"REHEARSE_ADDR": "localhost:9000"}, false},
		{map[string]string{"REHEARSE_ADDR": "0.0.0.0:8080"}, true},
		{map[string]string{"REHEARSE_ADDR": "0.0.0.0:8080", "APP_PASSWORD": "x"}, false},
		{map[string]string{"REHEARSE_ADDR": "0.0.0.0:8080", "REHEARSE_IN_CONTAINER": "1"}, false},
	}
	for _, tt := range tests {
		err := from(tt.env).Validate()
		if (err != nil) != tt.wantErr {
			t.Errorf("%v: err = %v, wantErr %v", tt.env, err, tt.wantErr)
		}
	}
}
