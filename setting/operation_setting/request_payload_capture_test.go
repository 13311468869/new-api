package operation_setting

import "testing"

func TestNormalizePayloadCaptureChannels(t *testing.T) {
	cases := map[string]string{
		"":              "",
		"150":           "150",
		" 150 , 151 ":   "150,151",
		"150,150":       "150",
		"150，151":       "150,151",
		"150,abc,-1,0":  "150",
		"1;2\n3":        "1,2,3",
		"   ":           "",
	}
	for input, want := range cases {
		if got := NormalizePayloadCaptureChannels(input); got != want {
			t.Fatalf("NormalizePayloadCaptureChannels(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestPayloadCaptureChannelSet(t *testing.T) {
	origin := PayloadCaptureChannels
	defer func() { PayloadCaptureChannels = origin }()

	PayloadCaptureChannels = ""
	if set := PayloadCaptureChannelSet(); set != nil {
		t.Fatalf("empty whitelist should mean all channels, got %v", set)
	}

	PayloadCaptureChannels = "150, 151"
	set := PayloadCaptureChannelSet()
	if len(set) != 2 {
		t.Fatalf("expect 2 channels, got %d", len(set))
	}
	if _, ok := set[150]; !ok {
		t.Fatal("channel 150 should be allowed")
	}
	if _, ok := set[152]; ok {
		t.Fatal("channel 152 should not be allowed")
	}
}
