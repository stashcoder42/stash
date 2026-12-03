package scraper

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stashapp/stash/pkg/models"
	"github.com/stretchr/testify/assert"
	"gopkg.in/yaml.v2"
)

const audioHTML = `
<html>
<body>
	<h1 class="title">Rainy Evening</h1>
	<span class="code">GWA-123</span>
	<div class="details">A calm spoken-word piece.</div>
	<span class="date">2026-11-30</span>
	<img class="cover" src="https://example.com/cover.jpg"/>
	<a class="studio" href="/studio/1">Night Voices</a>
	<ul class="tags">
		<li>ASMR</li>
		<li>Rain</li>
	</ul>
	<ul class="performers">
		<li>Jane Voice</li>
	</ul>
</body>
</html>
`

const audioScraperYAML = `name: Test Audio
audioByURL:
  - action: scrapeXPath
    url:
      - %[1]s
    scraper: audioScraper
xPathScrapers:
  audioScraper:
    audio:
      Title: //h1[@class="title"]
      Code: //span[@class="code"]
      Details: //div[@class="details"]
      Date: //span[@class="date"]
      Image: //img[@class="cover"]/@src
      URLs:
        fixed: %[1]s/audio/1
      Studio:
        Name: //a[@class="studio"]
      Tags:
        Name: //ul[@class="tags"]/li
      Performers:
        Name: //ul[@class="performers"]/li
`

func loadTestAudioDefinition(t *testing.T, url string) Definition {
	t.Helper()

	c := Definition{}
	if err := yaml.Unmarshal([]byte(fmt.Sprintf(audioScraperYAML, url)), &c); err != nil {
		t.Fatalf("Error loading yaml: %s", err.Error())
	}

	if err := c.validate(); err != nil {
		t.Fatalf("Error validating definition: %s", err.Error())
	}

	return c
}

func TestScrapeAudioByURL(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, audioHTML)
	}))
	defer ts.Close()

	c := loadTestAudioDefinition(t, ts.URL)

	s := scraperFromDefinition(c, mockGlobalConfig{})
	assert.True(t, s.supports(ScrapeContentTypeAudio))
	assert.True(t, s.supportsURL(ts.URL+"/audio/1", ScrapeContentTypeAudio))
	assert.False(t, s.supportsURL(ts.URL+"/audio/1", ScrapeContentTypeScene))

	content, err := s.viaURL(context.Background(), &http.Client{}, ts.URL+"/audio/1", ScrapeContentTypeAudio)
	if err != nil {
		t.Fatalf("Error scraping audio: %s", err.Error())
	}

	audio, ok := content.(*models.ScrapedAudio)
	if !ok {
		t.Fatalf("couldn't convert scraped content into an audio: %T", content)
	}

	verifyField(t, "Rainy Evening", audio.Title, "Title")
	verifyField(t, "GWA-123", audio.Code, "Code")
	verifyField(t, "A calm spoken-word piece.", audio.Details, "Details")
	verifyField(t, "2026-11-30", audio.Date, "Date")
	verifyField(t, "https://example.com/cover.jpg", audio.Image, "Image")
	assert.Equal(t, []string{ts.URL + "/audio/1"}, audio.URLs)

	if assert.NotNil(t, audio.Studio) {
		assert.Equal(t, "Night Voices", audio.Studio.Name)
	}

	if assert.Len(t, audio.Tags, 2) {
		assert.Equal(t, "ASMR", audio.Tags[0].Name)
		assert.Equal(t, "Rain", audio.Tags[1].Name)
	}

	if assert.Len(t, audio.Performers, 1) {
		verifyField(t, "Jane Voice", audio.Performers[0].Name, "Performer Name")
	}
}

func TestAudioScraperSpec(t *testing.T) {
	c := loadTestAudioDefinition(t, "https://example.com")

	spec := c.spec()
	if assert.NotNil(t, spec.Audio) {
		assert.Equal(t, []string{"https://example.com"}, spec.Audio.Urls)
		assert.Equal(t, []ScrapeType{ScrapeTypeURL}, spec.Audio.SupportedScrapes)
	}
	assert.Nil(t, spec.Scene)

	assert.Equal(t, []string{"https://example.com"}, urlsForType(spec, ScrapeContentTypeAudio))
}

func TestScrapeContentTypeAudioValid(t *testing.T) {
	assert.True(t, ScrapeContentTypeAudio.IsValid())
	assert.Contains(t, AllScrapeContentType, ScrapeContentTypeAudio)
}
