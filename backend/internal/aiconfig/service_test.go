package aiconfig

import "testing"

func TestDefaultConfigUsesThreeModelAttempts(t *testing.T) {
	if got := defaultConfig().MaxAttempts; got != 3 {
		t.Fatalf("default max attempts=%d, want 3", got)
	}
}

func TestDefaultConfigUsesCurrentContextAndChunkSizes(t *testing.T) {
	config := defaultConfig()
	if config.MaxInputTokens != 128000 {
		t.Fatalf("default max input tokens=%d, want 128000", config.MaxInputTokens)
	}
	if config.ChunkCharacters != 32000 {
		t.Fatalf("default chunk characters=%d, want 32000", config.ChunkCharacters)
	}
}

func TestValidateValuesChecksMaxInputTokens(t *testing.T) {
	valid := func(tokens int) error {
		return validateValues(
			ProviderDeepSeek, "https://api.deepseek.com", "deepseek-chat",
			ResponseFormatJSONObject, tokens, DefaultChunkCharacters, 180, 2,
		)
	}
	if err := valid(DefaultMaxInputTokens); err != nil {
		t.Fatalf("default max input tokens rejected: %v", err)
	}
	for _, tokens := range []int{12800, 20000000} {
		if err := valid(tokens); err != nil {
			t.Fatalf("max input tokens boundary %d rejected: %v", tokens, err)
		}
	}
	if err := valid(MinMaxInputTokens - 1); err == nil {
		t.Fatal("max input tokens below minimum must be rejected")
	}
	if err := valid(MaxMaxInputTokens + 1); err == nil {
		t.Fatal("max input tokens above maximum must be rejected")
	}
}

func TestValidateValuesChecksChunkCharacters(t *testing.T) {
	valid := func(characters int) error {
		return validateValues(
			ProviderDeepSeek, "https://api.deepseek.com", "deepseek-chat",
			ResponseFormatJSONObject, DefaultMaxInputTokens, characters, 180, 2,
		)
	}
	if err := valid(DefaultChunkCharacters); err != nil {
		t.Fatalf("default chunk characters rejected: %v", err)
	}
	for _, characters := range []int{12800, 20000000} {
		if err := valid(characters); err != nil {
			t.Fatalf("chunk characters boundary %d rejected: %v", characters, err)
		}
	}
	if err := valid(MinChunkCharacters - 1); err == nil {
		t.Fatal("chunk characters below minimum must be rejected")
	}
	if err := valid(MaxChunkCharacters + 1); err == nil {
		t.Fatal("chunk characters above maximum must be rejected")
	}
}
