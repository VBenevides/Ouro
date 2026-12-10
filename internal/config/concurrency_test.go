package config

import "testing"

func TestMaxParallelGatesValidation(t *testing.T) {
	for _, n := range []int{-1, 0, 1, 4} {
		cfg := Default(t.TempDir())
		value := n
		cfg.Quality.MaxParallelGates = &value
		err := cfg.Validate()
		if (err != nil) != (n <= 0) {
			t.Fatalf("limit=%d error=%v", n, err)
		}
	}
	cfg := Default(t.TempDir())
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}
