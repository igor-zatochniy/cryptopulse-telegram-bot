package cards

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

func wave(price, swing, trend float64) []float64 {
	history := make([]float64, 96)
	for i := range history {
		left := 1 - float64(i)/95
		history[i] = price * (1 + swing/100*math.Sin(float64(i)/10)*left + trend/100*left)
	}
	return history
}

func sampleCards() map[string]Card {
	change := 1.84
	ranges := []telegram.AlertRange{{Percent: 5, Up: 65388, Down: 59160}, {Percent: 10, Up: 68501, Down: 56047}, {Percent: 20, Up: 74729, Down: 49819}}
	quotes := []Quote{{Coin: "ETH", Price: 1774, Change: &change}, {Coin: "SOL", Price: 75.37}, {Coin: "USDT", Price: 45.74, InUAH: true}}
	base := Card{Coin: "BTC", Price: 62274, UAHRate: 45.74, History: wave(62274, 1, -2), Bot: "@btc_eth_usdt_bot", Time: "20:17, Київ"}
	with := func(kind Kind, change func(*Card)) Card {
		card := base
		card.Kind = kind
		change(&card)
		return card
	}
	return map[string]Card{
		"start":        with(Start, func(c *Card) { c.Up, c.Down, c.Change, c.Quotes = 65388, 59160, &change, quotes }),
		"watching up":  with(Watching, func(c *Card) { c.Up = 65388 }),
		"watching low": with(Watching, func(c *Card) { c.Down = 59160 }),
		"watching two": with(Watching, func(c *Card) { c.Up, c.Down = 65388, 59160 }),
		"levels":       with(Levels, func(c *Card) { c.Ranges = ranges }),
		"triggered up": with(Triggered, func(c *Card) { c.Up, c.Base, c.Percent = 62270, 59300, 5 }),
		"triggered low": with(Triggered, func(c *Card) {
			c.Down, c.Base, c.Percent = 62280, 65600, -5
		}),
	}
}

func render(t *testing.T, card Card) image.Image {
	t.Helper()
	data, err := card.Render()
	if err != nil {
		t.Fatalf("render %s: %v", card.Alt(), err)
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode %s: %v", card.Alt(), err)
	}
	return decoded
}

func at(picture image.Image, x, y float64) color.NRGBA {
	return color.NRGBAModel.Convert(picture.At(int(x*scale), int(y*scale))).(color.NRGBA)
}

func TestEveryCardRendersInEveryLanguage(t *testing.T) {
	heights := map[Kind]int{Start: 341, Watching: 304, Levels: 282, Triggered: 372}
	for name, card := range sampleCards() {
		for _, lang := range []string{"ua", "en", "ru"} {
			card.Lang = lang
			picture := render(t, card)
			if want := image.Pt(346*scale, heights[card.Kind]*scale); picture.Bounds().Size() != want {
				t.Errorf("%s/%s size = %v, want %v", name, lang, picture.Bounds().Size(), want)
			}
		}
	}
}

func TestLevelsAreDrawnAtTheirPrices(t *testing.T) {
	picture := render(t, sampleCards()["start"])
	// Рівні ±5% стоять на 57 одиниць вище й нижче поточної ціни; перший штрих починається від краю.
	if got := at(picture, 3, 143); got != rise {
		t.Errorf("upper level = %v, want %v", got, rise)
	}
	if got := at(picture, 3, 257); got != fall {
		t.Errorf("lower level = %v, want %v", got, fall)
	}
	if got := at(picture, 256, 200); got != white {
		t.Errorf("current price marker = %v, want %v", got, white)
	}
	if got := at(picture, 9, 143); got != background {
		t.Errorf("gap between dashes = %v, want background", got)
	}
}

// Rasterizer не обрізає форми за межами зображення: без маски лінія з'являлася б на протилежному краї.
func TestChartDoesNotLeakToTheOppositeEdge(t *testing.T) {
	picture := render(t, sampleCards()["watching up"])
	for y := 180.0; y < 268; y++ {
		if got := at(picture, cardWidth-1, y); got != background {
			t.Fatalf("pixel at right edge, y=%v: %v", y, got)
		}
	}
}

func TestExtremeCardsStillRender(t *testing.T) {
	change := -93.4
	cards := sampleCards()
	huge := cards["start"]
	huge.Price, huge.Up, huge.Down, huge.UAHRate, huge.Change = 987654321, 1037037037, 938271605, 999.99, &change
	huge.History = wave(987654321, 60, 900)
	far := cards["watching two"]
	far.Up, far.Down, far.History = 685014, 62000, wave(62274, 20, -90)
	near := cards["watching up"]
	near.Up = 62275
	flat := cards["triggered up"]
	flat.Up, flat.History = flat.Price, []float64{flat.Price, flat.Price}
	exact := cards["triggered low"]
	exact.Percent, exact.UAHRate = -99.99, 0
	for name, card := range map[string]Card{"huge": huge, "far": far, "near": near, "flat": flat, "exact": exact} {
		for _, lang := range []string{"ua", "en", "ru"} {
			card.Lang = lang
			picture := render(t, card)
			for y := 0; y < 130*scale; y++ {
				if got := color.NRGBAModel.Convert(picture.At(picture.Bounds().Dx()-2, y)); card.Kind != Triggered && got != background {
					t.Fatalf("%s/%s: text reaches the right edge at y=%d", name, lang, y/scale)
				}
			}
		}
	}
}

func TestInvalidCardsAreRejected(t *testing.T) {
	for name, spoil := range map[string]func(*Card){
		"unknown kind":     func(c *Card) { c.Kind = "poster" },
		"no coin":          func(c *Card) { c.Coin = "" },
		"no history":       func(c *Card) { c.History = nil },
		"one point":        func(c *Card) { c.History = c.History[:1] },
		"bad history":      func(c *Card) { c.History = []float64{1, math.NaN(), 2} },
		"infinite price":   func(c *Card) { c.Price = math.Inf(1) },
		"no level":         func(c *Card) { c.Up = 0 },
		"unsupported text": func(c *Card) { c.Coin = "币" },
	} {
		card := sampleCards()["start"]
		spoil(&card)
		if data, err := card.Render(); err == nil || data != nil {
			t.Errorf("%s: rendered %d bytes, err=%v", name, len(data), err)
		}
	}
}

func TestStoredCardRendersTheSamePicture(t *testing.T) {
	for name, card := range sampleCards() {
		encoded, err := json.Marshal(card)
		if err != nil {
			t.Fatal(err)
		}
		var restored Card
		if err := json.Unmarshal(encoded, &restored); err != nil {
			t.Fatal(err)
		}
		before, err := card.Render()
		if err != nil {
			t.Fatal(err)
		}
		if after, err := restored.Render(); err != nil || !bytes.Equal(before, after) {
			t.Errorf("%s changed after storage: %v", name, err)
		}
	}
}

func TestLabelsAreComplete(t *testing.T) {
	for lang, texts := range labels {
		for key, ukrainian := range labels["ua"] {
			if texts[key] == "" || strings.Count(texts[key], "%s") != strings.Count(ukrainian, "%s") {
				t.Errorf("%s/%s = %q", lang, key, texts[key])
			}
		}
	}
}

func BenchmarkRender(b *testing.B) {
	card := sampleCards()["triggered up"]
	for b.Loop() {
		if _, err := card.Render(); err != nil {
			b.Fatal(err)
		}
	}
}
