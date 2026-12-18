package category

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name, ct string
		want     Category
	}{
		{"DEEP AMAPIANO GOSPEL MIX.m4a", "", Music},
		{"movie.MP4", "", Video},
		{"clip.webm", "video/webm", Video},
		{"photo.JPG", "", Images},
		{"report.pdf", "", Documents},
		{"backup.tar.gz", "", Compressed},
		{"setup.exe", "", Programs},
		{"download", "audio/mpeg", Music},
		{"download", "video/mp4; charset=binary", Video},
		{"download", "application/zip", Compressed},
		{"download", "application/octet-stream", Other},
		{"noext", "", Other},
	}
	for _, c := range cases {
		if got := Classify(c.name, c.ct); got != c.want {
			t.Errorf("Classify(%q, %q) = %s, want %s", c.name, c.ct, got, c.want)
		}
	}
}
