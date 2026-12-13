package subtitles

import "testing"

func TestCheckReleaseNameEpisode(t *testing.T) {
	t.Parallel()
	w := ReleaseWork{Episode: true, Season: 3, Number: 2, Title: "The Brainy Bunch"}
	for _, c := range []struct{ name, verdict, what string }{
		{"The.Good.Place.S03E02.1080p.WEB.H264-NTb", NameSame, "S03E02"},
		{"the good place s03.e02 french", NameSame, "S03E02"},
		{"The Good Place - 03x02 - Le Club des intellos", NameSame, "S03E02"},
		{"The Good Place 3x02", NameSame, "S03E02"},
		{"The Good Place Season 3 Episode 2", NameSame, "S03E02"},
		{"The Good Place Saison 3 épisode 2", NameSame, "S03E02"},
		{"The.Good.Place.S03E01E02.720p", NameSame, "S03E02"},
		{"The.Good.Place.S03E01-E03", NameSame, "S03E02"},
		{"The.Good.Place.S03E01-02.HDTV", NameSame, "S03E02"},
		{"The.Good.Place.S03E05.720p.HDTV", NameOther, "S03E05"},
		{"The.Good.Place.S03E03E04", NameOther, "S03E03E04"},
		{"The Good Place (2016) S02E02 FRENCH", NameOther, "season 2"},
		{"The Good Place Season 2 Complete", NameOther, "season 2"},
		{"The.Good.Place.S02.1080p", NameOther, "season 2"},
		{"The Good Place Season 3 Complete", NameUnknown, ""},
		{"The.Good.Place.FRENCH.1920x1080.x264.DD5.1", NameUnknown, ""},
		{"Le Club des intellos", NameUnknown, ""},
		{"", NameUnknown, ""},
	} {
		if v, what := CheckReleaseName([]string{c.name}, w); v != c.verdict || what != c.what {
			t.Errorf("%q = %q %q, want %q %q", c.name, v, what, c.verdict, c.what)
		}
	}
}

func TestCheckReleaseNameFileNameWins(t *testing.T) {
	t.Parallel()
	w := ReleaseWork{Episode: true, Season: 3, Number: 2}
	for _, c := range []struct {
		names   []string
		verdict string
	}{
		{[]string{"The.Good.Place.S03E05.srt", "The.Good.Place.S03E02"}, NameOther},
		{[]string{"", "The.Good.Place.S03E02"}, NameSame},
		{[]string{"french.srt", "The.Good.Place.S03E02"}, NameSame},
	} {
		if v, _ := CheckReleaseName(c.names, w); v != c.verdict {
			t.Errorf("%q = %q, want %q", c.names, v, c.verdict)
		}
	}
}

func TestCheckReleaseNameFilm(t *testing.T) {
	t.Parallel()
	w := ReleaseWork{Title: "Night Tram", Year: 2019}
	for _, c := range []struct{ name, verdict, what string }{
		{"Night.Tram.2019.1080p", NameSame, "2019"},
		{"Night Tram (2020)", NameSame, "2019"},
		{"Night.Tram.1984.DVDRip", NameOther, "1984"},
		{"Night.Tram.S01E02", NameOther, "S01E02"},
		{"Night.Tram.1080p", NameUnknown, ""},
	} {
		if v, what := CheckReleaseName([]string{c.name}, w); v != c.verdict || what != c.what {
			t.Errorf("%q = %q %q, want %q %q", c.name, v, what, c.verdict, c.what)
		}
	}
	// A year in the title says nothing.
	w = ReleaseWork{Title: "1917", Year: 2019}
	if v, _ := CheckReleaseName([]string{"1917.1080p"}, w); v != NameUnknown {
		t.Errorf("1917.1080p = %q, want unknown", v)
	}
	if v, _ := CheckReleaseName([]string{"1917.2019.1080p"}, w); v != NameSame {
		t.Errorf("1917.2019.1080p = %q, want same", v)
	}
}

func TestRankPutsOtherNamesLast(t *testing.T) {
	t.Parallel()
	cands := []Candidate{
		{ID: "a", Release: "The.Good.Place.S03E05.1080p.WEB"},
		{ID: "b", Release: "The.Good.Place.S03E02.720p"},
		{ID: "c", Release: "Something.S03E05", HashMatch: true}, // a hash match is the file itself
	}
	CheckReleaseNames(cands, ReleaseWork{Episode: true, Season: 3, Number: 2})
	Rank(cands, "The.Good.Place.S03E02.1080p.WEB", 0)
	if got := cands[0].ID + cands[1].ID + cands[2].ID; got != "cba" {
		t.Errorf("order = %s, want cba", got)
	}
	if cands[2].NameCheck != NameOther || cands[2].NameSays != "S03E05" {
		t.Errorf("a = %q %q", cands[2].NameCheck, cands[2].NameSays)
	}
}

func TestCheckReleaseNameOtherShow(t *testing.T) {
	t.Parallel()
	w := ReleaseWork{Episode: true, Season: 1, Number: 6, Title: "A Few Words",
		ShowTitles: []string{"Law and the City", "서초동", "Law and the City"}}
	for _, c := range []struct{ name, verdict, what string }{
		{"Law.and.the.City.S01E06.1080p.WEB", NameSame, "S01E06"},
		{"Law and the City (2025) - S01E06 - A Few Words of Kindness", NameSame, "S01E06"},
		{"[Group] Law and the City - S01E06", NameSame, "S01E06"},
		{"서초동.S01E06.1080p", NameSame, "S01E06"},
		{"S01E06.1080p.WEB", NameSame, "S01E06"},
		{"The.Pitt.S01E06", NameOther, "The Pitt"},
		{"This.city.is.ours.S01E06.WEB-DL", NameOther, "This city is ours"},
		{"Law.and.Order.S01E06", NameOther, "Law and Order"},
		{"The.Sisters.Grimm.s01e06.1080p.web", NameOther, "The Sisters Grimm"},
		{"[Judas] Mizu Zokusei - S01E06", NameOther, "Mizu Zokusei"},
		{"Flower and Asura (Hanashura) S01E06 VOSTFR", NameOther, "Flower and Asura"},
		{"The.Pitt.S01E07", NameOther, "S01E07"}, // the number first
	} {
		if v, what := CheckReleaseName([]string{c.name}, w); v != c.verdict || what != c.what {
			t.Errorf("%q = %q %q, want %q %q", c.name, v, what, c.verdict, c.what)
		}
	}
	// Found under the show's ids: the name is not checked for the show.
	cands := []Candidate{{ID: "a", Release: "Seochodong.S01E06", ByID: true}, {ID: "b", Release: "Seochodong.S01E06"}}
	CheckReleaseNames(cands, w)
	if cands[0].NameCheck != NameSame || cands[1].NameCheck != NameOther {
		t.Errorf("by id = %q, by text = %q", cands[0].NameCheck, cands[1].NameCheck)
	}
}
