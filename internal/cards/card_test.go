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
	quotes := []Quote{{Coin: "ETH", Price: 1774, Change: &change}, {Coin: "SOL", Price: 75.37}, {Coin: "USD", Price: 45.74, InUAH: true}}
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
		"mine":       {Kind: Mine, UAHRate: 45.74, Alerts: sampleAlerts(3), Bot: base.Bot, Time: base.Time},
		"digest":     {Kind: Digest, UAHRate: 45.74, Quotes: append([]Quote{{Coin: "BTC", Price: 62274, Change: &change}}, quotes...), Bot: base.Bot, Time: "09:00", Date: "26 грудня"},
		"invite":     {Kind: Invite, Slots: []Slots{{Have: 10, Added: 5}, {Have: 10, Added: 5}}},
		"invite max": {Kind: Invite, Slots: []Slots{{Have: 30}, {Have: 10, Added: 5}}},
		"burst": {Kind: Burst, UAHRate: 45.74, Bot: base.Bot, Time: "27.12, 16:05", Minutes: 10, Alerts: []Alert{
			{Coin: "BTC", Price: 61980, Base: 65413, Target: 62142, Percent: -5, History: wave(61980, 1, 5)},
			{Coin: "ETH", Price: 1549, Base: 1637, Target: 1555, Percent: -5, History: wave(1549, 1, 5)},
			{Coin: "SOL", Price: 80.9, Base: 76.85, Target: 80.69, Percent: 5, History: wave(80.9, 1, -5)},
		}},
		"mine long": {Kind: Mine, UAHRate: 45.74, Alerts: sampleAlerts(11), Bot: base.Bot, Time: base.Time},
	}
}

func sampleAlerts(count int) []Alert {
	alerts := []Alert{
		{Coin: "BTC", Price: 66240, Base: 65388, Target: 68683},
		{Coin: "SOL", Price: 76.85, Base: 67, Target: 81.6, State: Removed},
		{Coin: "ETH", Price: 1752, Base: 1821, Target: 1638},
		{Coin: "BNB", Price: 571.2, Base: 560, Target: 571, State: Fired},
	}
	for len(alerts) < count {
		alerts = append(alerts, alerts...)
	}
	return alerts[:count]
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
	heights := map[Kind]int{Start: 341, Watching: 304, Levels: 282, Triggered: 372, Digest: 51 + 44 + 3*34 + 34, Invite: 236}
	for name, card := range sampleCards() {
		for _, lang := range []string{"ua", "en", "ru"} {
			card.Lang = lang
			picture := render(t, card)
			height := heights[card.Kind]
			switch rows := len(card.Alerts); {
			case card.Kind == Burst:
				height = 66 + 82*rows + 34
			case rows > maxFullRows:
				height = 46*rows + 34
			case rows > 0:
				height = 106*rows + 34
			}
			if want := image.Pt(346*scale, height*scale); picture.Bounds().Size() != want {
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
	mine := Card{Kind: Mine, UAHRate: 999.99, Bot: "@btc_eth_usdt_bot", Time: "20:17, Київ", Alerts: []Alert{
		{Coin: "BTC", Price: 987654321, Base: 187654321, Target: 1987654321}, {Coin: "BNB", Price: 465, Base: 731.81, Target: 1317},
		{Coin: "SOL", Price: 0.0123, Base: 0.0124, Target: 0.0001},
	}}
	soared := 12405.5
	digest := Card{Kind: Digest, UAHRate: 999.99, Time: "09:00", Date: "December 26", Bot: "@btc_eth_usdt_bot", Quotes: []Quote{
		{Coin: "BTC", Price: 987654321, Change: &change}, {Coin: "ETH", Price: 1234567, Change: &soared}, {Coin: "USD", Price: 999.99, InUAH: true},
	}}
	exact := cards["triggered low"]
	exact.Percent, exact.UAHRate = -99.99, 0
	for name, card := range map[string]Card{"huge": huge, "far": far, "near": near, "flat": flat, "exact": exact, "mine": mine, "digest": digest} {
		for _, lang := range []string{"ua", "en", "ru"} {
			card.Lang = lang
			picture := render(t, card)
			for y := 0; y < 130*scale; y++ {
				if got := color.NRGBAModel.Convert(picture.At(picture.Bounds().Dx()-2, y)); card.Kind != Triggered && got != background && got != divider {
					t.Fatalf("%s/%s: text reaches the right edge at y=%d", name, lang, y/scale)
				}
			}
		}
	}
}

// Маркер стоїть там, де ціна на шляху від встановлення до рівня, і не виходить за межі смуги.
func TestAlertProgressFollowsThePrice(t *testing.T) {
	card := sampleCards()["mine"]
	card.Alerts = []Alert{
		{Coin: "BTC", Price: 105, Base: 100, Target: 110}, {Coin: "ETH", Price: 95, Base: 100, Target: 110}, {Coin: "SOL", Price: 98, Base: 100, Target: 90},
	}
	picture := render(t, card)
	for i, want := range []float64{172, 22, 82} {
		if got := at(picture, want, 106*float64(i)+55); got != white {
			t.Errorf("alert %d marker = %v at x=%v, want white", i, got, want)
		}
	}
	if got := at(picture, 100, 55); got != rise {
		t.Errorf("passed part of the way = %v, want %v", got, rise)
	}
	if got := at(picture, 50, 106*2+55); got != fall {
		t.Errorf("passed part of the fall = %v, want %v", got, fall)
	}
	if got := at(picture, 250, 55); got != grid {
		t.Errorf("rest of the way = %v, want %v", got, grid)
	}
}

func TestInvalidAlertRowsAreRejected(t *testing.T) {
	for name, alerts := range map[string][]Alert{
		"none": nil, "no coin": {{Price: 1, Base: 1, Target: 2}}, "no price": {{Coin: "BTC", Base: 1, Target: 2}},
		"no way": {{Coin: "BTC", Price: 1, Base: 2, Target: 2}}, "infinite": {{Coin: "BTC", Price: 1, Base: 1, Target: math.Inf(1)}},
	} {
		if data, err := (Card{Kind: Mine, Alerts: alerts}).Render(); err == nil || data != nil {
			t.Errorf("%s: rendered %d bytes, err=%v", name, len(data), err)
		}
	}
}

func TestInvalidDigestIsRejected(t *testing.T) {
	broken := math.NaN()
	for name, quotes := range map[string][]Quote{
		"none": nil, "no coin": {{Price: 1}}, "no price": {{Coin: "BTC"}}, "bad change": {{Coin: "BTC", Price: 1, Change: &broken}},
	} {
		if data, err := (Card{Kind: Digest, Quotes: quotes}).Render(); err == nil || data != nil {
			t.Errorf("%s: rendered %d bytes, err=%v", name, len(data), err)
		}
	}
}

func TestInvalidInviteIsRejected(t *testing.T) {
	for name, slots := range map[string][]Slots{
		"none": nil, "one side": {{Have: 10}}, "empty side": {{Have: 10}, {}}, "negative": {{Have: 10}, {Have: 20, Added: -5}}, "too many": {{Have: 10}, {Have: maxSlots, Added: 1}},
	} {
		if data, err := (Card{Kind: Invite, Slots: slots}).Render(); err == nil || data != nil {
			t.Errorf("%s: rendered %d bytes, err=%v", name, len(data), err)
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

// Свічення малюється зменшеним, тож перевіряємо головне: біля лінії воно яскраве, далі слабшає й зникає.
func TestGlowFadesAwayFromTheLine(t *testing.T) {
	c := newCanvas(100, 100, color.NRGBA{A: 0xff})
	c.glow(strokePath(6, point{20, 50}, point{80, 50}), 5, color.NRGBA{255, 255, 255, 255})
	previous := 256
	for _, distance := range []int{0, 5, 10, 15, 25} {
		level := int(c.pixels.RGBAAt(50*scale, (50-distance)*scale).R)
		if mirrored := int(c.pixels.RGBAAt(50*scale-1, (50+distance)*scale-1).R); level-mirrored > 6 || mirrored-level > 6 {
			t.Errorf("glow is shifted at %d: %d above, %d below", distance, level, mirrored)
		}
		if level >= previous || (distance == 5 && level < 40) || (distance == 25 && level != 0) {
			t.Errorf("glow at distance %d is %d, closer it is %d", distance, level, previous)
		}
		previous = level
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

// Поля обох колонок однакові: перша крапка починається там, де текст, а остання закінчується за таке саме поле до краю.
func TestInviteColumnsHaveEqualMargins(t *testing.T) {
	picture := render(t, sampleCards()["invite"])
	const firstRow = 120.0
	first, last := -1.0, -1.0
	for x := 0.0; x < cardWidth; x += 0.5 {
		if at(picture, x, firstRow) == background || (x > 171 && x < 175) {
			continue
		}
		if first < 0 {
			first = x
		}
		last = x
	}
	if left, right := first, cardWidth-last; math.Abs(left-sideMargin) > 1 || math.Abs(right-sideMargin) > 1 {
		t.Errorf("margins = %.1f and %.1f, want %.1f", left, right, sideMargin)
	}
}

// Спільний відсоток стоїть у заголовку, лише коли він однаковий, а колір заголовка — коли збігається напрямок.
func TestBurstTitleColorFollowsDirection(t *testing.T) {
	card := sampleCards()["burst"]
	inTitle := func(picture image.Image, ink color.NRGBA) bool {
		for y := 14.0; y < 52; y++ {
			for x := sideMargin; x < 200; x++ {
				if at(picture, x, y) == ink {
					return true
				}
			}
		}
		return false
	}
	if picture := render(t, card); !inTitle(picture, white) || inTitle(picture, fall) {
		t.Error("mixed directions need a neutral title")
	}
	card.Alerts = card.Alerts[:2]
	if picture := render(t, card); !inTitle(picture, fall) {
		t.Error("falling title has no falling color")
	}
}

func TestBurstRejectsIncompleteData(t *testing.T) {
	complete := sampleCards()["burst"].Alerts
	broken := func(change func(*Alert)) []Alert {
		alerts := append([]Alert(nil), complete...)
		change(&alerts[1])
		return alerts
	}
	for name, alerts := range map[string][]Alert{
		"one alert":     complete[:1],
		"too many":      append(append(append([]Alert(nil), complete...), complete...), complete...),
		"no history":    broken(func(a *Alert) { a.History = nil }),
		"bad history":   broken(func(a *Alert) { a.History = []float64{1, math.NaN()} }),
		"no percentage": broken(func(a *Alert) { a.Percent = 0 }),
		"no price":      broken(func(a *Alert) { a.Price = 0 }),
	} {
		if data, err := (Card{Kind: Burst, Alerts: alerts}).Render(); err == nil || data != nil {
			t.Errorf("%s is rendered", name)
		}
	}
}
