package fanart_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/fanart/fanarttest"
	"github.com/metadatarr/metadatarr/internal/secret"
)

func TestFetch(t *testing.T) {
	f := fanarttest.New(t, "key")
	f.AddMovie("550",
		fanarttest.Logo{ID: "1", Lang: "en", Likes: 2, HD: true},
		fanarttest.Logo{ID: "2", Lang: "", Likes: 5, HD: true},
		fanarttest.Logo{ID: "3", Lang: "fr", Likes: 2})
	f.AddTV("81189", fanarttest.Logo{ID: "9", Lang: "de", Likes: 1, HD: true})
	c := f.Client("key", "")
	ctx := context.Background()

	e, err := c.Fetch(ctx, fanart.KindMovie, "550")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, im := range e.Images {
		got = append(got, im.ID+":"+im.Language)
	}
	// Most liked first; HD before SD on ties; "00" means no text.
	if want := []string{"2:", "1:en", "3:fr"}; !reflect.DeepEqual(got, want) {
		t.Errorf("images = %v, want %v", got, want)
	}
	if hd, sd := e.Images[0], e.Images[2]; hd.Width != 800 || sd.Width != 400 || hd.URL != fanarttest.LogoURL("movies/550", "2") {
		t.Errorf("sizes/url: %+v %+v", hd, sd)
	}

	tv, err := c.Fetch(ctx, fanart.KindTV, "81189")
	if err != nil || len(tv.Images) != 1 || tv.Images[0].Language != "de" || tv.Kind != fanart.KindTV {
		t.Errorf("tv = %+v, %v", tv, err)
	}

	tests := []struct {
		name string
		c    *fanart.Client
		kind string
		id   string
		want error
	}{
		{"not found", c, fanart.KindMovie, "1", fanart.ErrNotFound},
		{"bad key", f.Client("wrong", ""), fanart.KindMovie, "550", fanart.ErrUnauthorized},
		{"no key", f.Client("", ""), fanart.KindMovie, "550", fanart.ErrNoKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.c.Fetch(ctx, tt.kind, tt.id); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestRetriesAndClientKey(t *testing.T) {
	f := fanarttest.New(t, "key")
	f.AddMovie("550", fanarttest.Logo{ID: "1", Lang: "en"})
	f.RateLimitNext(2)
	c := f.Client("key", secret.String("personal"))
	if _, err := c.Fetch(context.Background(), fanart.KindMovie, "550"); err != nil {
		t.Fatal(err)
	}
	if n := f.Count("/v3/movies/550"); n != 3 {
		t.Errorf("requests = %d, want 3 (two 429s, then success)", n)
	}
	if f.ClientKeys[len(f.ClientKeys)-1] != "personal" {
		t.Errorf("client-key header = %q", f.ClientKeys)
	}
}

func TestValidate(t *testing.T) {
	f := fanarttest.New(t, "key")
	ctx := context.Background()
	if err := f.Client("key", "").Validate(ctx); err != nil {
		t.Errorf("good key: %v", err) // 404 on the test movie still proves the key works
	}
	if err := f.Client("nope", "").Validate(ctx); !errors.Is(err, fanart.ErrUnauthorized) {
		t.Errorf("bad key: %v", err)
	}
}

func TestURLs(t *testing.T) {
	full := "https://assets.fanart.tv/fanart/movies/550/hdmovielogo/x.png"
	if got := fanart.PreviewURL(full); got != "https://assets.fanart.tv/preview/movies/550/hdmovielogo/x.png" {
		t.Errorf("preview = %q", got)
	}
	if got := fanart.PageURL(fanart.KindTV, "81189"); got != "https://fanart.tv/series/81189" {
		t.Errorf("tv page = %q", got)
	}
	if got := fanart.PageURL(fanart.KindMovie, "550"); got != "https://fanart.tv/movie/550" {
		t.Errorf("movie page = %q", got)
	}
}

func TestFetchCollection(t *testing.T) {
	f := fanarttest.New(t, "key")
	f.AddCollection("263", fanarttest.Logo{ID: "dk", Lang: "fr", HD: true})
	f.AddMovie("550", fanarttest.Logo{ID: "fc", Lang: "en", HD: true}) // a movie: has an IMDb ID
	c := f.Client("key", "")
	ctx := context.Background()

	tests := []struct {
		name, kind, id string
		wantLogos      int
		wantErr        error
	}{
		{"collection", fanart.KindCollection, "263", 1, nil},
		{"same ID is a movie: not the collection", fanart.KindCollection, "550", 0, fanart.ErrNotFound},
		{"movie lookups are unchanged", fanart.KindMovie, "550", 1, nil},
		{"unknown collection", fanart.KindCollection, "1", 0, fanart.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, err := c.Fetch(ctx, tt.kind, tt.id)
			if !errors.Is(err, tt.wantErr) || len(e.Images) != tt.wantLogos {
				t.Fatalf("Fetch = %+v, %v", e, err)
			}
			if err == nil && (e.Kind != tt.kind || e.Images[0].Width != 800) {
				t.Errorf("entity = %+v", e)
			}
		})
	}
	if n := f.Count("/v3/movies/263"); n != 1 {
		t.Errorf("collection requested %d times on the movie endpoint", n)
	}
}
