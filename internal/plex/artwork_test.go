package plex_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/secret"
)

func TestArtworkOptions(t *testing.T) {
	ctx := context.Background()
	srv := plextest.NewPMS(t, "m1", "tok")
	srv.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films"})
	srv.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "Matrix"},
		plex.Metadata{RatingKey: "102", Type: "movie", Title: "Heat"})
	agent := plex.ArtworkOption{Key: "/library/metadata/101/file?url=metadata%3A%2F%2FclearLogos%2Fa",
		RatingKey: "metadata://clearLogos/a", Thumb: "/library/metadata/101/file?url=metadata%3A%2F%2FclearLogos%2Fa",
		Provider: "tv.plex.agents.movie"}
	remote := plex.ArtworkOption{Key: "https://image.tmdb.org/t/p/original/l.png", Thumb: "https://image.tmdb.org/t/p/w300/l.png"}
	srv.SetArtworkOptions("101", "clearLogos", agent, remote, plex.ArtworkOption{})
	pms := plex.NewPMS(srv.URL, secret.String("tok"), "c1")

	tests := []struct {
		name, key, kind string
		want            []string // rating keys
		wantErr         bool
	}{
		{"agent and remote logos, entries without a key dropped", "101", "logo",
			[]string{"metadata://clearLogos/a", "https://image.tmdb.org/t/p/original/l.png"}, false},
		{"no options", "102", "logo", []string{}, false},
		{"other kind, none listed", "101", "poster", []string{}, false},
		{"unknown kind", "101", "banner", nil, true},
		{"unknown item", "999", "logo", nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pms.ArtworkOptions(ctx, tc.key, tc.kind)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			keys := []string{}
			for _, o := range got {
				keys = append(keys, o.RatingKey)
			}
			if !slices.Equal(keys, tc.want) {
				t.Errorf("rating keys = %q, want %q", keys, tc.want)
			}
		})
	}
	got, _ := pms.ArtworkOptions(ctx, "101", "logo")
	if got[0].Provider != "tv.plex.agents.movie" || got[0].Thumb != agent.Thumb || got[0].Selected {
		t.Errorf("agent option = %+v", got[0])
	}
	if _, err := plex.NewPMS(srv.URL, secret.String("bad"), "c1").ArtworkOptions(ctx, "101", "logo"); !errors.Is(err, plex.ErrUnauthorized) {
		t.Errorf("bad token: err = %v", err)
	}
}

func TestSelectArtwork(t *testing.T) {
	ctx := context.Background()
	srv := plextest.NewPMS(t, "m1", "tok")
	srv.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films"})
	srv.SetItems("1", plex.Metadata{RatingKey: "101", Type: "movie", Title: "Matrix"})
	srv.SetArtworkOptions("101", "clearLogos", plex.ArtworkOption{Key: "/k", RatingKey: "metadata://clearLogos/a"})
	pms := plex.NewPMS(srv.URL, secret.String("tok"), "c1")

	if err := pms.SelectArtwork(ctx, "101", "logo", "metadata://clearLogos/a"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"PUT /library/metadata/101/clearLogo?url=metadata%3A%2F%2FclearLogos%2Fa",
		"PUT /library/metadata/101?clearLogo.locked=1",
	}
	if got := srv.Writes(); !slices.Equal(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
	if opts, _ := pms.ArtworkOptions(ctx, "101", "logo"); !opts[0].Selected {
		t.Error("option not selected")
	}
	if md, _ := pms.Item(ctx, "101"); !slices.ContainsFunc(md.Image, func(im plex.Image) bool { return im.Type == "clearLogo" }) {
		t.Errorf("item images = %+v, want a clearLogo", md.Image)
	}
	for _, tc := range []struct{ kind, option string }{{"logo", "metadata://other"}, {"logo", ""}, {"banner", "x"}} {
		if err := pms.SelectArtwork(ctx, "101", tc.kind, tc.option); err == nil {
			t.Errorf("SelectArtwork(%q, %q): want an error", tc.kind, tc.option)
		}
	}
}
