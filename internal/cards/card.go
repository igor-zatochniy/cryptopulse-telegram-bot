// Package cards малює неонові картки з ціною та рівнями алертів, які бот надсилає як фото.
package cards

import (
	"errors"
	"fmt"
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

type Kind string

const (
	// Start — ціна зараз і два рівні, на які можна поставити алерт.
	Start Kind = "start"
	// Watching — підтвердження: за якими рівнями стежить бот.
	Watching Kind = "watching"
	// Levels — вибір рівня на графіку за місяць.
	Levels Kind = "levels"
	// Triggered — ціна дійшла до рівня.
	Triggered Kind = "triggered"
	// Mine — активні алерти чату та відстань до кожного рівня.
	Mine Kind = "mine"
	// Digest — ціни всіх монет і зміна за добу раз на день.
	Digest Kind = "digest"
	// Invite — скільки місць для алертів отримають людина та її друг.
	Invite Kind = "invite"
	// Burst — кілька рівнів, які спрацювали майже одночасно.
	Burst Kind = "burst"
)

// MaxBurst — скільки рівнів вміщується на картці Burst.
const MaxBurst = 6

// Quote — стовпчик з ціною іншої монети під графіком.
type Quote struct {
	Coin   string   `json:"coin"`
	Price  float64  `json:"price"`
	Change *float64 `json:"change,omitempty"`
	// InUAH — офіційний курс валюти в гривнях: замість зміни за добу під ним стоїть джерело.
	InUAH bool `json:"in_uah,omitempty"`
}

// Стани рядка на картці Mine; порожній означає, що бот стежить за рівнем.
const (
	Removed = "removed"
	Fired   = "fired"
)

// Alert — рядок картки Mine: шлях ціни від Base до Target. На картці Burst Price — ціна спрацювання.
type Alert struct {
	Coin   string  `json:"coin"`
	Price  float64 `json:"price"`
	Base   float64 `json:"base"`
	Target float64 `json:"target"`
	State  string  `json:"state,omitempty"`
	// Percent і History потрібні лише картці Burst: відсоток алерта зі знаком і графік монети за добу.
	Percent float64   `json:"percent,omitempty"`
	History []float64 `json:"history,omitempty"`
}

// Slots — місця для алертів: скільки вже є і скільки додасться.
type Slots struct {
	Have  int `json:"have"`
	Added int `json:"added,omitempty"`
}

func (s Slots) total() int { return s.Have + s.Added }

// Card містить усе потрібне для малювання, тому картку можна зберегти в черзі й намалювати під час відправлення.
type Card struct {
	Kind    Kind      `json:"kind"`
	Lang    string    `json:"lang"`
	Coin    string    `json:"coin"`
	Price   float64   `json:"price"`
	History []float64 `json:"history"`
	// UAHRate — курс долара до гривні; 0, якщо свіжого курсу немає.
	UAHRate float64 `json:"uah_rate,omitempty"`
	// Change — зміна за добу у відсотках.
	Change *float64 `json:"change,omitempty"`
	// Up і Down — ціни рівнів; 0, якщо рівня з цього боку немає.
	Up   float64 `json:"up,omitempty"`
	Down float64 `json:"down,omitempty"`
	// Percent — відсоток алерта зі знаком, Base — ціна, від якої його рахували.
	Percent float64               `json:"percent,omitempty"`
	Base    float64               `json:"base,omitempty"`
	Ranges  []telegram.AlertRange `json:"ranges,omitempty"`
	Quotes  []Quote               `json:"quotes,omitempty"`
	Alerts  []Alert               `json:"alerts,omitempty"`
	// Slots на картці Invite: спершу власні місця, потім місця друга.
	Slots []Slots `json:"slots,omitempty"`
	// Bot і Time — підпис унизу картки; на Digest Time стоїть у заголовку, а внизу — Date.
	Bot  string `json:"bot,omitempty"`
	Time string `json:"time,omitempty"`
	Date string `json:"date,omitempty"`
	// Minutes на картці Burst: за скільки хвилин спрацювали всі рівні.
	Minutes int `json:"minutes,omitempty"`
}

var (
	background = color.NRGBA{0x08, 0x0a, 0x1c, 0xff}
	white      = color.NRGBA{0xff, 0xff, 0xff, 0xff}
	rise       = color.NRGBA{0x3d, 0xe8, 0xff, 0xff}
	fall       = color.NRGBA{0xff, 0x6a, 0xb8, 0xff}
	gold       = color.NRGBA{0xff, 0xd3, 0x3d, 0xff}
	muted      = color.NRGBA{0xb9, 0xc0, 0xe6, 0xff}
	divider    = color.NRGBA{0x23, 0x29, 0x53, 0xff}
	grid       = color.NRGBA{0x2a, 0x31, 0x62, 0xff}
)

const (
	cardWidth    = 346.0
	sideMargin   = 18.0
	footerHeight = 34.0
	minHistory   = 2
)

var labels = map[string]map[string]string{
	"ua": {"now": "%s зараз", "day": "%s за добу", "watching": "Стежу за %s", "level": "твій рівень %s", "per": "%s за 1 %s", "month": "30 днів", "current": "зараз", "nbu": "курс НБУ", "at": "зараз %s", "left": "ще %s", "removed": "прибрано", "fired": "спрацював", "daily": "зміна за добу", "you": "Тобі", "friend": "Другові", "places": "%d місць", "within": "%s за %d хв", "mark": "рівень %s"},
	"en": {"now": "%s now", "day": "%s in 24 h", "watching": "Watching %s", "level": "your level %s", "per": "%s per 1 %s", "month": "30 days", "current": "now", "nbu": "NBU rate", "at": "now %s", "left": "%s left", "removed": "removed", "fired": "fired", "daily": "24 h change", "you": "You", "friend": "Your friend", "places": "%d slots", "within": "%s in %d min", "mark": "level %s"},
	"ru": {"now": "%s сейчас", "day": "%s за сутки", "watching": "Слежу за %s", "level": "твой уровень %s", "per": "%s за 1 %s", "month": "30 дней", "current": "сейчас", "nbu": "курс НБУ", "at": "сейчас %s", "left": "ещё %s", "removed": "убран", "fired": "сработал", "daily": "изменение за сутки", "you": "Тебе", "friend": "Другу", "places": "%d мест", "within": "%s за %d мин", "mark": "уровень %s"},
}

func label(lang, key string) string {
	if text := labels[lang][key]; text != "" {
		return text
	}
	return labels["ua"][key]
}

func validPrice(price float64) bool {
	return price > 0 && !math.IsInf(price, 0) && !math.IsNaN(price)
}

// Validate відхиляє дані, з яких не вийде правдивий графік.
func (c Card) Validate() error {
	if c.Kind == Mine {
		return validateAlerts(c.Alerts)
	}
	if c.Kind == Digest {
		return validateQuotes(c.Quotes)
	}
	if c.Kind == Invite {
		return validateSlots(c.Slots)
	}
	if c.Kind == Burst {
		return validateBurst(c.Alerts)
	}
	if !validPrice(c.Price) || c.Coin == "" {
		return errors.New("card needs a coin with a valid price")
	}
	if len(c.History) < minHistory {
		return errors.New("card needs price history")
	}
	for _, price := range c.History {
		if !validPrice(price) {
			return errors.New("card history has an invalid price")
		}
	}
	switch c.Kind {
	case Start:
		if !validPrice(c.Up) || !validPrice(c.Down) {
			return errors.New("start card needs both levels")
		}
	case Watching:
		if !validPrice(c.Up) && !validPrice(c.Down) {
			return errors.New("watching card needs a level")
		}
	case Levels:
		if len(c.Ranges) == 0 {
			return errors.New("levels card needs ranges")
		}
	case Triggered:
		if !validPrice(c.Base) || c.Percent == 0 || (!validPrice(c.Up) && !validPrice(c.Down)) {
			return errors.New("triggered card needs its level and base price")
		}
	default:
		return fmt.Errorf("unknown card kind %q", c.Kind)
	}
	return nil
}

func validateQuotes(quotes []Quote) error {
	if len(quotes) == 0 {
		return errors.New("digest card needs quotes")
	}
	for _, quote := range quotes {
		if quote.Coin == "" || !validPrice(quote.Price) || (quote.Change != nil && (math.IsNaN(*quote.Change) || math.IsInf(*quote.Change, 0))) {
			return errors.New("digest card has an invalid quote")
		}
	}
	return nil
}

func validateSlots(slots []Slots) error {
	if len(slots) != 2 {
		return errors.New("invite card needs slots of both people")
	}
	for _, side := range slots {
		if side.Have < 0 || side.Added < 0 || side.total() < 1 || side.total() > maxSlots {
			return errors.New("invite card has an invalid number of slots")
		}
	}
	return nil
}

func validateBurst(alerts []Alert) error {
	if len(alerts) < 2 || len(alerts) > MaxBurst {
		return errors.New("burst card has an invalid number of alerts")
	}
	for _, alert := range alerts {
		if alert.Percent == 0 || len(alert.History) < minHistory || slices.ContainsFunc(alert.History, func(price float64) bool { return !validPrice(price) }) {
			return errors.New("burst card needs the percentage and price history of every alert")
		}
	}
	return validateAlerts(alerts)
}

func validateAlerts(alerts []Alert) error {
	if len(alerts) == 0 {
		return errors.New("alerts card needs alerts")
	}
	for _, alert := range alerts {
		if alert.Coin == "" || !validPrice(alert.Price) || !validPrice(alert.Base) || !validPrice(alert.Target) || alert.Base == alert.Target {
			return errors.New("alerts card has an invalid alert")
		}
	}
	return nil
}

// Render малює картку й повертає PNG. Помилка не має зупиняти повідомлення: його можна надіслати текстом.
func (c Card) Render() (encoded []byte, err error) {
	defer func() {
		if failure := recover(); failure != nil {
			encoded, err = nil, fmt.Errorf("render price card: %v", failure)
		}
	}()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	faces, err := loadTypefaces()
	if err != nil {
		return nil, err
	}
	p := &painter{card: c, faces: faces}
	switch c.Kind {
	case Start:
		p.start()
	case Watching:
		p.watching()
	case Levels:
		p.levels()
	case Triggered:
		p.triggered()
	case Mine:
		p.mine()
	case Digest:
		p.digest()
	case Invite:
		p.invite()
	case Burst:
		p.burst()
	}
	if p.err != nil {
		return nil, p.err
	}
	data, err := encodePNG(p.pixels)
	if err != nil {
		return nil, fmt.Errorf("encode price card: %w", err)
	}
	return data, nil
}

// painter запам'ятовує першу помилку тексту, щоб макет читався без перевірки після кожного рядка.
type painter struct {
	*canvas
	card  Card
	faces typefaces
	err   error
}

func (p *painter) begin(height float64) { p.canvas = newCanvas(cardWidth, height, background) }

func (p *painter) width(style textStyle, text string) float64 {
	width, err := style.layout(text, nil)
	if err != nil && p.err == nil {
		p.err = err
	}
	return width / scale
}

// fit зменшує шрифт, якщо рядок ширший за доступне місце.
func (p *painter) fit(style textStyle, text string, available float64) textStyle {
	if width := p.width(style, text); width > available {
		style.size *= available / width
	}
	return style
}

// baseline ставить рядок у коробку висотою lineHeight, як CSS.
func (s textStyle) baseline(top, lineHeight float64) float64 {
	content := (s.face.ascent + s.face.descent) * s.size
	return top + (lineHeight-content)/2 + s.face.ascent*s.size
}

func (p *painter) text(style textStyle, x, top, lineHeight float64, ink color.NRGBA, text string) {
	outline, _, err := style.outline(text, x, style.baseline(top, lineHeight))
	if err != nil {
		if p.err == nil {
			p.err = err
		}
		return
	}
	p.fill(outline, ink)
}

func (p *painter) textRight(style textStyle, right, top, lineHeight float64, ink color.NRGBA, text string) {
	p.text(style, right-p.width(style, text), top, lineHeight, ink, text)
}

func (p *painter) display(size float64) textStyle {
	return textStyle{face: p.faces.displayMedium, size: size}
}

func (p *painter) displayTight(size float64) textStyle {
	return textStyle{face: p.faces.displayMedium, size: size, spacing: -0.03}
}

func (p *painter) body(size float64) textStyle { return textStyle{face: p.faces.text, size: size} }

func (p *painter) usd(price float64) string { return telegram.FormatUSD(p.card.Lang, price) }

func (p *painter) uah(priceUSD float64) string {
	return telegram.FormatUAH(p.card.Lang, priceUSD*p.card.UAHRate)
}

func direction(up bool) color.NRGBA {
	if up {
		return rise
	}
	return fall
}

// change малює трикутник напрямку й відсоток. Повертає ширину, щоб рядок можна було притиснути праворуч.
func (p *painter) change(style textStyle, x, top, lineHeight, percent float64, format string, paint bool) float64 {
	text := fmt.Sprintf(format, fmt.Sprintf("%.2f%%", math.Abs(percent)))
	if fmt.Sprintf("%.2f", math.Abs(percent)) == "0.00" {
		if paint {
			p.text(style, x, top, lineHeight, muted, text)
		}
		return p.width(style, text)
	}
	side, gap := style.size*0.86, style.size*0.27
	if paint {
		p.triangle(style, x, top, lineHeight, percent > 0, direction(percent > 0))
		p.text(style, x+side+gap, top, lineHeight, direction(percent > 0), text)
	}
	return side + gap + p.width(style, text)
}

// triangle малює ▲ або ▼ заввишки з цифри: у шрифтах карток цих знаків немає.
func (p *painter) triangle(style textStyle, x, top, lineHeight float64, up bool, ink color.NRGBA) {
	side, bottom := style.size*0.86, style.baseline(top, lineHeight)
	peak := bottom - style.size*0.76
	if !up {
		bottom, peak = peak, bottom
	}
	var shape path
	shape.polygon(scaled([]point{{x, bottom}, {x + side, bottom}, {x + side/2, peak}})...)
	p.fill(shape, ink)
}

func (p *painter) footer(top float64) { p.signature(top, p.card.Time) }

// signature — нижній рядок картки: бот ліворуч і час або дата праворуч.
func (p *painter) signature(top float64, right string) {
	p.rect(0, top, cardWidth, top+1, divider)
	y := top + footerHeight/2
	x := sideMargin
	p.line(rise, 2, point{x + 1, y + 1}, point{x + 5, y + 1}, point{x + 7, y - 5}, point{x + 10.5, y + 5}, point{x + 13, y + 1}, point{x + 19, y + 1})
	p.text(p.body(12), x+27, top+1, footerHeight-1, muted, p.card.Bot)
	p.textRight(p.body(12), cardWidth-sideMargin, top+1, footerHeight-1, muted, right)
}

// chart переводить ціну у вертикальну координату: відсотки від поточної ціни відкладаються від nowY.
type chart struct {
	price, nowY, perPercent float64
}

func (c chart) y(price float64) float64 { return c.nowY - (price/c.price-1)*100*c.perPercent }

// perPercentFor підбирає масштаб: бажаний, якщо історія вміщується, інакше дрібніший, але не менший за least.
func (p *painter) perPercentFor(wanted, least, above, below float64) float64 {
	result := wanted
	for _, price := range p.card.History {
		percent := (price/p.card.Price - 1) * 100
		if percent > 0 {
			result = min(result, above/percent)
		} else if percent < 0 {
			result = min(result, below/-percent)
		}
	}
	return max(result, least)
}

func (p *painter) historyPoints(right float64, y func(price float64) float64) []point {
	const left = -4.0
	// Точки далеко за межами картки лише збільшували б буфер: лінія там однаково обрізана.
	visible := func(price float64) float64 { return min(max(y(price), -100), 480) }
	last := len(p.card.History)
	points := make([]point, 0, last+1)
	for i, price := range p.card.History {
		points = append(points, point{left + (right-left)*float64(i)/float64(last), visible(price)})
	}
	return append(points, point{right, visible(p.card.Price)})
}

func (p *painter) curve(points []point, width, glowWidth, sigma float64, ink color.NRGBA) {
	p.glow(strokePath(glowWidth, points...), sigma, withAlpha(ink, 0.55))
	p.line(ink, width, points...)
}

func (p *painter) marker(x, y, radius, halo float64, ink color.NRGBA) {
	p.dot(x, y, halo, withAlpha(ink, 0.3))
	p.dot(x, y, radius, white)
}

// arrow веде від поточної ціни до рівня; занадто короткий проміжок лишає без стрілки.
func (p *painter) arrow(x, from, to float64, ink color.NRGBA) {
	step := 1.0
	if to < from {
		step = -1
	}
	from, to = from+12*step, to-9*step
	if (to-from)*step < 14 {
		return
	}
	p.line(ink, 2.5, point{x, from}, point{x, to})
	p.line(ink, 2.5, point{x - 7, to - 8*step}, point{x, to}, point{x + 7, to - 8*step})
}

// caption малює підпис на підкладці кольору фону, щоб лінія графіка не заважала читати.
func (p *painter) caption(x, top float64, ink color.NRGBA, text string) {
	style := p.body(13)
	p.rect(x-4, top, x+p.width(style, text)+4, top+18, withAlpha(background, 0.72))
	p.text(style, x, top, 18, ink, text)
}

func (p *painter) levelCaption(percent, price float64) string {
	return telegram.FormatAlertPercent(percent) + "  " + p.usd(price)
}

func distance(price, target float64) float64 { return (target/price - 1) * 100 }

func (p *painter) start() {
	const chartBottom, height = 268.0, 341.0
	p.begin(height)
	view := chart{price: p.card.Price, nowY: 200}
	view.perPercent = p.bothLevelsScale(57, 78, 62)
	p.bothLevels(view, 256, 290, chartBottom)

	p.text(p.body(15), sideMargin, 14, 20, muted, fmt.Sprintf(label(p.card.Lang, "now"), p.card.Coin))
	if p.card.Change != nil {
		format := label(p.card.Lang, "day")
		width := p.change(p.body(15), 0, 14, 20, *p.card.Change, format, false)
		p.change(p.body(15), cardWidth-sideMargin-width, 14, 20, *p.card.Change, format, true)
	}
	price := p.usd(p.card.Price)
	p.text(p.fit(p.displayTight(45), price, cardWidth-2*sideMargin), sideMargin, 34, 52, white, price)
	if p.card.UAHRate > 0 {
		p.text(p.display(19), sideMargin, 87, 25, gold, p.uah(p.card.Price))
	}
	p.quotes(chartBottom)
}

// bothLevelsScale ставить дальший рівень на відстань gap, але тримає обидва рівні й, наскільки можливо, історію на картці.
func (p *painter) bothLevelsScale(gap, above, below float64) float64 {
	up := max(distance(p.card.Price, p.card.Up), 0.01)
	down := max(-distance(p.card.Price, p.card.Down), 0.01)
	wanted := gap / max(up, down)
	return p.perPercentFor(wanted, wanted/2, above, below)
}

// bothLevels малює графік між верхнім і нижнім рівнями.
func (p *painter) bothLevels(view chart, nowX, arrowX, bottom float64) {
	up, down := view.y(p.card.Up), view.y(p.card.Down)
	p.withClip(0, 118, cardWidth, bottom, func() {
		p.dashes(up, 0, cardWidth, 2, 6, 6, rise)
		p.dashes(down, 0, cardWidth, 2, 6, 6, fall)
		p.curve(p.historyPoints(nowX, view.y), 2.5, 7.5, 5, white)
		p.line(withAlpha(white, 0.6), 2, point{nowX, view.nowY}, point{arrowX, view.nowY})
		p.arrow(arrowX, view.nowY, up, rise)
		p.arrow(arrowX, view.nowY, down, fall)
		p.marker(nowX, view.nowY, 5, 11, white)
		// Підпис стоїть між рівнем і ціною, а якщо там тісно — з іншого боку рівня.
		upTop, downTop := up+6, down-24
		if view.nowY-up < 27 {
			upTop = up - 24
		}
		if down-view.nowY < 27 {
			downTop = down + 6
		}
		p.caption(sideMargin, upTop, rise, p.levelCaption(distance(p.card.Price, p.card.Up), p.card.Up))
		p.caption(sideMargin, downTop, fall, p.levelCaption(distance(p.card.Price, p.card.Down), p.card.Down))
	})
}

func (p *painter) quotes(top float64) {
	p.rect(0, top, cardWidth, top+1, divider)
	type column struct {
		quote Quote
		price string
		width float64
	}
	var columns []column
	total := 0.0
	for _, quote := range p.card.Quotes {
		price := p.usd(quote.Price)
		if quote.InUAH {
			price = telegram.FormatUAH(p.card.Lang, quote.Price)
		}
		width := max(p.width(p.body(12), quote.Coin), p.width(p.body(14), price))
		if quote.InUAH {
			width = max(width, p.width(p.body(12), label(p.card.Lang, "nbu")))
		} else if quote.Change != nil {
			width = max(width, p.change(p.body(12), 0, 0, 16, *quote.Change, "%s", false))
		}
		columns = append(columns, column{quote, price, width})
		total += width
	}
	if len(columns) == 0 {
		return
	}
	gap := 0.0
	if len(columns) > 1 {
		gap = (cardWidth - 2*sideMargin - total) / float64(len(columns)-1)
	}
	x := sideMargin
	for _, column := range columns {
		p.text(p.body(12), x, top+10, 16, muted, column.quote.Coin)
		p.text(p.body(14), x, top+27, 19, white, column.price)
		if column.quote.InUAH {
			p.text(p.body(12), x, top+47, 16, muted, label(p.card.Lang, "nbu"))
		} else if column.quote.Change != nil {
			p.change(p.body(12), x, top+47, 16, *column.quote.Change, "%s", true)
		}
		x += column.width + gap
	}
}

func (p *painter) watching() {
	const chartBottom = 270.0
	p.begin(chartBottom + footerHeight)
	both := p.card.Up > 0 && p.card.Down > 0
	ink := white
	switch {
	case both:
		view := chart{price: p.card.Price, nowY: 198}
		view.perPercent = p.bothLevelsScale(54, 74, 62)
		p.bothLevels(view, 256, 290, chartBottom)
	default:
		ink = p.oneLevel(chartBottom)
	}

	p.dot(28, 25, 10, ink)
	p.line(background, 2.4, point{23.5, 25.3}, point{26.5, 28.3}, point{32.5, 21.9})
	p.text(p.body(15), 46, 15, 20, ink, fmt.Sprintf(label(p.card.Lang, "watching"), p.card.Coin))
	if both {
		for i, level := range []float64{p.card.Up, p.card.Down} {
			top := 40 + 34*float64(i)
			p.text(p.displayTight(27), sideMargin, top, 34, direction(i == 0), p.usd(level))
			if p.card.UAHRate > 0 {
				p.textRight(p.body(15), cardWidth-sideMargin, top, 34, gold, p.uah(level))
			}
		}
	} else {
		target := max(p.card.Up, p.card.Down)
		price := p.usd(target)
		p.text(p.fit(p.displayTight(40), price, cardWidth-2*sideMargin), sideMargin, 40, 46, white, price)
		if p.card.UAHRate > 0 {
			p.text(p.display(19), sideMargin, 88, 25, gold, p.uah(target))
		}
	}
	p.footer(chartBottom)
}

// oneLevel малює шлях від поточної ціни до єдиного рівня й повертає колір напрямку.
func (p *painter) oneLevel(bottom float64) color.NRGBA {
	const nowX = 262.0
	target, up := p.card.Up, true
	view := chart{price: p.card.Price, nowY: 226}
	wanted, above, below := 75.0, 104.0, 34.0
	if target <= 0 {
		target, up = p.card.Down, false
		view.nowY = 172
		wanted, above, below = 70, 50, 88
	}
	ink := direction(up)
	percent := distance(p.card.Price, target)
	span := max(math.Abs(percent), 0.01)
	view.perPercent = p.perPercentFor(wanted/span, 45/span, above, below)
	y := view.y(target)
	p.withClip(0, 118, cardWidth, bottom, func() {
		p.dashes(y, 0, cardWidth, 2, 6, 6, ink)
		p.ring(nowX, y, 14, 1.5, withAlpha(ink, 0.6))
		p.ring(nowX, y, 24, 1.5, withAlpha(ink, 0.36))
		p.curve(p.historyPoints(nowX, view.y), 2.5, 7.5, 5, white)
		p.arrow(nowX, view.nowY, y, ink)
		p.marker(nowX, view.nowY, 5, 11, white)
		style := p.body(16)
		text := telegram.FormatAlertPercent(percent)
		p.text(style, min(284, cardWidth-8-p.width(style, text)), (view.nowY+y)/2-10, 20, ink, text)
	})
	return ink
}

func (p *painter) levels() {
	const height, axis, middle = 282.0, 192.0, 141.0
	p.begin(height)
	widest := 0.0
	for _, levels := range p.card.Ranges {
		widest = max(widest, levels.Percent)
	}
	view := chart{price: p.card.Price, nowY: middle, perPercent: 122 / max(widest, 0.01)}
	p.rect(axis, 0, cardWidth, middle, withAlpha(rise, 0.07))
	p.rect(axis, middle, cardWidth, height, withAlpha(fall, 0.08))

	type row struct {
		y, percent, price float64
	}
	var rows []row
	for _, levels := range p.card.Ranges {
		rows = append(rows, row{view.y(levels.Up), levels.Percent, levels.Up}, row{view.y(levels.Down), -levels.Percent, levels.Down})
	}
	for _, level := range rows {
		p.dashes(level.y, 0, axis, 1, 3, 5, grid)
		p.line(direction(level.percent > 0), 3, point{axis + 1.5, level.y}, point{212.5, level.y})
	}
	p.withClip(0, 0, axis+12, height, func() {
		p.curve(p.historyPoints(axis, view.y), 2.5, 7.5, 5, white)
	})
	p.line(white, 3, point{axis, middle}, point{212.5, middle})
	p.marker(axis, middle, 5, 11, white)

	name, month := p.display(24), label(p.card.Lang, "month")
	backdrop := max(p.width(name, p.card.Coin), p.width(p.body(13), month))
	p.rect(sideMargin-6, 12, sideMargin+backdrop+6, 62, withAlpha(background, 0.72))
	p.text(name, sideMargin, 14, 29, white, p.card.Coin)
	p.text(p.body(13), sideMargin, 42, 18, muted, month)

	drawRow := func(y float64, ink color.NRGBA, name string, price float64) {
		const left, right = 224.0, 330.0
		style, text := p.body(14), p.usd(price)
		p.text(style, left, y-12, 24, ink, name)
		p.textRight(p.fit(style, text, right-left-p.width(style, name)-7), right, y-12, 24, white, text)
	}
	drawRow(middle, muted, label(p.card.Lang, "current"), p.card.Price)
	for _, level := range rows {
		drawRow(level.y, direction(level.percent > 0), telegram.FormatAlertPercent(level.percent), level.price)
	}
}

func (p *painter) triggered() {
	const chartBottom, nowX = 338.0, 300.0
	p.begin(chartBottom + footerHeight)
	up := p.card.Percent > 0
	ink, target := direction(up), p.card.Up
	if !up {
		target = p.card.Down
	}

	// Ціна, рівень і вся історія мають вміститися між підписами вгорі та нижнім краєм.
	low, high := min(p.card.Price, target), max(p.card.Price, target)
	for _, price := range p.card.History {
		low, high = min(low, price), max(high, price)
	}
	const top, bottom = 190.0, 314.0
	y := func(price float64) float64 {
		if high == low {
			return (top + bottom) / 2
		}
		return bottom - (price-low)/(high-low)*(bottom-top)
	}
	nowY := y(p.card.Price)
	p.withClip(0, 0, cardWidth, chartBottom, func() {
		for _, ring := range []struct{ radius, opacity float64 }{{26, 0.6}, {48, 0.36}, {74, 0.2}, {104, 0.1}} {
			p.ring(nowX, nowY, ring.radius, 1.5, withAlpha(ink, ring.opacity))
		}
		p.dashes(y(target), 0, cardWidth, 2, 6, 6, withAlpha(white, 0.85))
		p.curve(p.historyPoints(nowX, y), 4, 9, 6, ink)
		p.marker(nowX, nowY, 7, 15, ink)
		captionTop := y(target) + 8
		if y(target) > (top+bottom)/2 {
			captionTop = y(target) - 27
		}
		p.caption(sideMargin, captionTop, white, fmt.Sprintf(label(p.card.Lang, "level"), p.usd(target)))
	})

	p.text(p.display(22), sideMargin, 16, 26.4, white, p.card.Coin)
	percent := telegram.FormatAlertPercent(p.card.Percent)
	style := p.fit(textStyle{face: p.faces.displayBold, size: 78, spacing: -0.04}, percent, cardWidth-2*sideMargin)
	outline, _, err := style.outline(percent, 14, style.baseline(37, 85.8))
	if err != nil {
		p.err = err
		return
	}
	p.glow(outline, 13, withAlpha(ink, 0.5))
	p.fill(outline, ink)

	difference := math.Abs(p.card.Price - p.card.Base)
	money := p.usd(difference)
	if p.card.UAHRate > 0 {
		money = p.uah(difference)
	}
	sign := "+"
	if !up {
		sign = "−"
	}
	per := fmt.Sprintf(label(p.card.Lang, "per"), sign+money, p.card.Coin)
	p.text(p.fit(p.body(19), per, cardWidth-2*sideMargin), sideMargin, 128, 24.7, gold, per)
	p.footer(chartBottom)
}

// maxFullRows — скільки алертів вміщується з усіма подробицями; довший список стискаємо, щоб Telegram не зменшував картку.
const maxFullRows = 4

func (p *painter) mine() {
	const fullRow, compactRow = 106.0, 46.0
	row, draw := fullRow, p.fullAlert
	if len(p.card.Alerts) > maxFullRows {
		row, draw = compactRow, p.compactAlert
	}
	bottom := row * float64(len(p.card.Alerts))
	p.begin(bottom + footerHeight)
	for i, alert := range p.card.Alerts {
		top := row * float64(i)
		if i > 0 {
			p.rect(0, top, cardWidth, top+1, divider)
		}
		draw(alert, top)
	}
	p.footer(bottom)
}

// tone приглушує кольори прибраного алерта.
func (alert Alert) tone(ink color.NRGBA) color.NRGBA {
	if alert.State != Removed {
		return ink
	}
	return mix(ink, background, 0.4)
}

// status повертає напис праворуч і його колір: скільки лишилося до рівня або що сталося з алертом.
func (p *painter) status(alert Alert) (string, color.NRGBA) {
	switch alert.State {
	case Removed:
		return label(p.card.Lang, "removed"), alert.tone(direction(alert.Target > alert.Base))
	case Fired:
		return label(p.card.Lang, "fired"), gold
	}
	left := telegram.FormatDistance(distance(alert.Price, alert.Target))
	return fmt.Sprintf(label(p.card.Lang, "left"), left), direction(alert.Target > alert.Base)
}

// target малює ▲ або ▼ з ціною рівня й повертає ширину напису.
func (p *painter) target(style textStyle, alert Alert, x, top, lineHeight float64, paint bool) float64 {
	price, offset := p.usd(alert.Target), style.size*1.13
	if paint {
		p.triangle(style, x, top, lineHeight, alert.Target > alert.Base, alert.tone(white))
		p.text(style, x+offset, top, lineHeight, alert.tone(white), price)
	}
	return offset + p.width(style, price)
}

// progress показує, яку частину шляху від ціни встановлення до рівня вже пройдено.
func (p *painter) progress(alert Alert, y, width, radius float64) {
	const left, right = sideMargin + 4, cardWidth - sideMargin - 6
	done := min(max((alert.Price-alert.Base)/(alert.Target-alert.Base), 0), 1)
	if alert.State == Fired {
		done = 1
	}
	x := left + (right-left)*done
	p.line(alert.tone(grid), width, point{left, y}, point{right, y})
	if done > 0 {
		p.line(alert.tone(direction(alert.Target > alert.Base)), width, point{left, y}, point{x, y})
	}
	p.line(alert.tone(white), 3, point{right + 2, y - radius - 1}, point{right + 2, y + radius + 1})
	p.dot(x, y, radius, alert.tone(white))
}

func (p *painter) fullAlert(alert Alert, top float64) {
	const right = cardWidth - sideMargin
	status, ink := p.status(alert)
	p.text(p.display(19), sideMargin, top+15, 23, alert.tone(white), alert.Coin)
	p.textRight(p.display(19), right, top+15, 23, ink, status)
	p.progress(alert, top+55, 5, 6)

	const gap = 8.0
	style := p.body(13)
	now := fmt.Sprintf(label(p.card.Lang, "at"), p.usd(alert.Price))
	hryvnia, extra := "", 0.0
	if p.card.UAHRate > 0 {
		hryvnia, extra = p.uah(alert.Target), gap
	}
	width := p.width(style, now) + p.target(style, alert, 0, 0, 0, false) + p.width(style, hryvnia)
	if available := right - sideMargin - 2*gap - extra; width > available {
		style.size *= available / width
	}
	line := top + 72
	p.text(style, sideMargin, line, 18, alert.tone(muted), now)
	p.textRight(style, right, line, 18, alert.tone(gold), hryvnia)
	x := right - p.width(style, hryvnia) - extra - p.target(style, alert, 0, 0, 0, false)
	p.target(style, alert, x, line, 18, true)
}

func (p *painter) compactAlert(alert Alert, top float64) {
	status, ink := p.status(alert)
	p.text(p.display(14), sideMargin, top+7, 20, alert.tone(white), alert.Coin)
	p.target(p.body(13), alert, sideMargin+50, top+7, 20, true)
	p.textRight(p.display(14), cardWidth-sideMargin, top+7, 20, ink, status)
	p.progress(alert, top+35, 3.5, 4)
}

func (p *painter) digest() {
	const header, firstRow, row = 51.0, 44.0, 34.0
	bottom := header + firstRow + row*float64(len(p.card.Quotes)-1)
	p.begin(bottom + footerHeight)
	p.text(p.display(22), sideMargin, 15, 26, white, p.card.Time)
	p.textRight(p.body(13), cardWidth-sideMargin, 20, 18, muted, label(p.card.Lang, "daily"))

	top := header
	for i, quote := range p.card.Quotes {
		height, style := row, p.body(14)
		if i == 0 {
			height, style = firstRow, p.body(17)
		}
		p.rect(sideMargin, top-1, cardWidth-sideMargin, top, divider)
		p.digestRow(quote, style, top, height)
		top += height
	}
	p.signature(bottom, p.card.Date)
}

// digestRow — монета, ціна в доларах, ціна в гривні та зміна за добу; числа вирівняні праворуч у своїх колонках.
func (p *painter) digestRow(quote Quote, style textStyle, top, height float64) {
	const priceRight, hryvniaRight, right = 142.0, 252.0, cardWidth - sideMargin
	column := func(edge, width float64, ink color.NRGBA, text string) {
		p.textRight(p.fit(style, text, width), edge, top, height, ink, text)
	}
	p.text(style, sideMargin, top, height, white, quote.Coin)
	if quote.InUAH {
		column(hryvniaRight, hryvniaRight-priceRight-8, gold, telegram.FormatUAH(p.card.Lang, quote.Price))
		p.textRight(p.body(12), right, top, height, muted, label(p.card.Lang, "nbu"))
		return
	}
	column(priceRight, 76, white, p.usd(quote.Price))
	if p.card.UAHRate > 0 {
		column(hryvniaRight, hryvniaRight-priceRight-8, gold, p.uah(quote.Price))
	}
	if quote.Change != nil {
		small := p.body(14)
		if width := p.change(small, 0, 0, height, *quote.Change, "%s", false); width > right-hryvniaRight-6 {
			small.size *= (right - hryvniaRight - 6) / width
		}
		p.change(small, right-p.change(small, 0, 0, height, *quote.Change, "%s", false), top, height, *quote.Change, "%s", true)
	}
}

const (
	slotsInRow = 5
	maxSlots   = 50
)

// invite малює місця для алертів двома колонками: наявні темні, подаровані золоті.
func (p *painter) invite() {
	const height, middle, firstRow = 236.0, 173.0, 120.0
	p.begin(height)
	p.rect(middle-1, 20, middle+1, 216, divider)
	most := 0
	for _, side := range p.card.Slots {
		most = max(most, side.total())
	}
	step := 30.0
	if rows := (most + slotsInRow - 1) / slotsInRow; rows > 3 {
		step = 64 / float64(rows-1)
	}
	// Обидві колонки мають однакові поля: край ряду крапок збігається з краєм тексту.
	const columnWidth = middle - 2*sideMargin
	radius := min(10, step*0.4)
	gap := (columnWidth - 2*radius) / (slotsInRow - 1)
	for i, name := range []string{"you", "friend"} {
		side, left := p.card.Slots[i], sideMargin+middle*float64(i)
		p.text(p.body(15), left, 18, 20, muted, label(p.card.Lang, name))
		amount, ink := fmt.Sprintf("+%d", side.Added), gold
		if side.Added == 0 {
			amount, ink = fmt.Sprintf("%d", side.Have), white
		}
		p.text(p.displayTight(44), left, 42, 50, ink, amount)
		for slot := range side.total() {
			ink := color.NRGBA{0x39, 0x41, 0x7a, 0xff}
			if slot >= side.Have {
				ink = gold
			}
			p.dot(left+radius+gap*float64(slot%slotsInRow), firstRow+step*float64(slot/slotsInRow), radius, ink)
		}
		p.text(p.body(13), left, 200, 18, muted, fmt.Sprintf(label(p.card.Lang, "places"), side.total()))
	}
}

// burst показує рівні, що спрацювали разом: кожен рядок — графік за добу, рівень і ціна в момент спрацювання.
func (p *painter) burst() {
	const header, row, right = 66.0, 82.0, cardWidth - sideMargin
	alerts := p.card.Alerts
	bottom := header + row*float64(len(alerts))
	p.begin(bottom + footerHeight)

	// Спільний відсоток або, якщо вони різні, скільки рівнів спрацювало.
	count, ink := telegram.LevelsCount(p.card.Lang, len(alerts)), direction(alerts[0].Percent > 0)
	title, same := telegram.FormatAlertPercent(alerts[0].Percent), true
	for _, alert := range alerts {
		same = same && alert.Percent == alerts[0].Percent
		if (alert.Percent > 0) != (alerts[0].Percent > 0) {
			ink = white
		}
	}
	period := fmt.Sprintf(label(p.card.Lang, "within"), count, max(p.card.Minutes, 1))
	if !same {
		title = count
		period = strings.TrimSpace(strings.TrimPrefix(period, count))
	}
	note := p.body(14)
	noteWidth := p.width(note, period)
	style := p.fit(textStyle{face: p.faces.displayBold, size: 36, spacing: -0.03}, title, right-sideMargin-noteWidth-12)
	outline, _, err := style.outline(title, sideMargin, style.baseline(12, 42))
	if err != nil {
		p.err = err
		return
	}
	p.glow(outline, 9, withAlpha(ink, 0.5))
	p.fill(outline, ink)
	p.text(note, right-noteWidth, 31, 19, muted, period)

	for i, alert := range alerts {
		p.burstRow(alert, header+row*float64(i))
	}
	p.footer(bottom)
}

func (p *painter) burstRow(alert Alert, top float64) {
	const chartLeft, chartRight, chartTop, chartBottom, right = 84.0, 164.0, 18.0, 64.0, cardWidth - sideMargin
	ink := direction(alert.Percent > 0)
	p.rect(0, top, cardWidth, top+1, divider)
	p.text(p.display(19), sideMargin, top+29, 24, white, alert.Coin)

	low, high := min(alert.Price, alert.Target), max(alert.Price, alert.Target)
	for _, price := range alert.History {
		low, high = min(low, price), max(high, price)
	}
	y := func(price float64) float64 {
		if high == low {
			return top + (chartTop+chartBottom)/2
		}
		return top + chartBottom - (price-low)/(high-low)*(chartBottom-chartTop)
	}
	points := make([]point, 0, len(alert.History)+1)
	for i, price := range alert.History {
		points = append(points, point{chartLeft + (chartRight-chartLeft)*float64(i)/float64(len(alert.History)), y(price)})
	}
	points = append(points, point{chartRight, y(alert.Price)})
	p.dashes(y(alert.Target), chartLeft, chartRight+8, 1.5, 4, 4, withAlpha(white, 0.7))
	p.line(ink, 2.5, points...)
	p.dot(chartRight, y(alert.Price), 4.5, white)

	const textLeft = chartRight + 16
	price := p.usd(alert.Price)
	p.textRight(p.fit(p.display(18), price, right-textLeft), right, top+11, 23, white, price)
	line := top + 36
	if p.card.UAHRate > 0 {
		p.textRight(p.fit(p.body(13), p.uah(alert.Price), right-textLeft), right, line, 17, gold, p.uah(alert.Price))
		line += 19
	}
	level := fmt.Sprintf(label(p.card.Lang, "mark"), p.usd(alert.Target))
	p.textRight(p.fit(p.body(13), level, right-textLeft), right, line, 17, muted, level)
}

// Alt описує картку словами: для журналів і перевірок, що малюнок збігається з текстом повідомлення.
func (c Card) Alt() string {
	parts := []string{string(c.Kind)}
	for _, alert := range c.Alerts {
		parts = append(parts, alert.Coin, telegram.FormatUSD(c.Lang, alert.Target))
	}
	if c.Kind == Digest {
		for _, quote := range c.Quotes {
			parts = append(parts, quote.Coin)
		}
	}
	for _, side := range c.Slots {
		parts = append(parts, fmt.Sprintf("%d+%d", side.Have, side.Added))
	}
	if c.Kind == Mine || c.Kind == Digest || c.Kind == Invite || c.Kind == Burst {
		return strings.Join(parts, " ")
	}
	parts = append(parts, c.Coin, telegram.FormatUSD(c.Lang, c.Price))
	for _, level := range []float64{c.Up, c.Down} {
		if level > 0 {
			parts = append(parts, telegram.FormatUSD(c.Lang, level))
		}
	}
	return strings.Join(parts, " ")
}
