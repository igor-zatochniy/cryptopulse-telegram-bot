package app

import (
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/cards"
	apptelegram "github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/telegram"
)

// messageCard — картка в черзі відправлення. Малюється перед надсиланням, тому повтор не залежить від кешу цін.
type messageCard struct {
	// Caption — підпис під карткою; порожній означає, що підходить повний текст повідомлення.
	Caption string     `json:"caption,omitempty"`
	Card    cards.Card `json:"card"`
	// silent не зберігається в черзі: про звук вирішуємо під час відправлення.
	silent bool
}

func (c *messageCard) encode() string {
	if c == nil {
		return ""
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		slog.Warn("price card is skipped", "error", err)
		return ""
	}
	return string(encoded)
}

func decodeMessageCard(raw string) *messageCard {
	if raw == "" {
		return nil
	}
	var card messageCard
	if err := json.Unmarshal([]byte(raw), &card); err != nil {
		slog.Warn("stored price card is unreadable; sending text", "error", err)
		return nil
	}
	return &card
}

// newCard перевіряє картку до черги: без історії або з неповними даними повідомлення лишається текстовим.
func (a *App) newCard(card cards.Card, caption string) *messageCard {
	if !a.priceCardsEnabled {
		return nil
	}
	if a.bot != nil && a.bot.Self.UserName != "" {
		card.Bot = "@" + a.bot.Self.UserName
	}
	if err := card.Validate(); err != nil {
		return nil
	}
	return &messageCard{Caption: caption, Card: card}
}

func (a *App) baseCard(kind cards.Kind, lang, symbol string, price float64, now time.Time) cards.Card {
	card := cards.Card{Kind: kind, Lang: lang, Coin: coinLabel(symbol), Price: price}
	history := a.priceCache.History(symbol, now)
	card.History = history.Day
	if kind == cards.Levels {
		card.History = history.Month
	}
	if rate, ok := a.uahRate(now); ok {
		card.UAHRate = rate
	}
	return card
}

func (a *App) startCard(lang string, levels apptelegram.AlertRange, caption string, now time.Time) *messageCard {
	symbol := startCoin + "USDT"
	entry, _ := a.priceCache.Load(symbol)
	card := a.baseCard(cards.Start, lang, symbol, entry.Current, now)
	card.Up, card.Down = levels.Up, levels.Down
	if change, ok := a.priceCache.DayChange(symbol, now); ok {
		card.Change = &change
	}
	for _, coin := range trackedCoins {
		other, ok := a.priceCache.Load(coin.Symbol)
		if coin.Symbol == symbol || !ok {
			continue
		}
		quote := cards.Quote{Coin: coin.Label, Price: other.Current}
		if change, ok := a.priceCache.DayChange(coin.Symbol, now); ok {
			quote.Change = &change
		}
		card.Quotes = append(card.Quotes, quote)
	}
	if card.UAHRate > 0 {
		card.Quotes = append(card.Quotes, cards.Quote{Coin: uahRateLabel, Price: card.UAHRate, InUAH: true})
	}
	return a.newCard(card, caption)
}

func (a *App) levelsCard(lang, symbol string, price float64, ranges []apptelegram.AlertRange, caption string, now time.Time) *messageCard {
	card := a.baseCard(cards.Levels, lang, symbol, price, now)
	card.Ranges = ranges
	return a.newCard(card, caption)
}

func (a *App) watchingCard(lang, symbol string, price float64, alerts []priceAlert, now time.Time) *messageCard {
	card := a.baseCard(cards.Watching, lang, symbol, price, now)
	for _, alert := range alerts {
		if alert.Percent > 0 {
			card.Up = alert.Target
		} else {
			card.Down = alert.Target
		}
	}
	card.Time = now.In(a.kyivLoc).Format("15:04") + ", " + apptelegram.Text(lang, "city")
	return a.newCard(card, "")
}

func (a *App) triggeredCard(alert priceAlert, price float64, observedAt time.Time) *messageCard {
	card := a.baseCard(cards.Triggered, alert.Lang, alert.Symbol, price, time.Now().UTC())
	card.Percent, card.Base = alert.Percent, alert.Base
	if alert.Percent > 0 {
		card.Up = alert.Target
	} else {
		card.Down = alert.Target
	}
	card.Time = observedAt.In(a.kyivLoc).Format("02.01, 15:04")
	return a.newCard(card, "")
}

// cardImages малює по одній картці за раз, щоб сплеск алертів не займав пам'ять і процесор,
// і пам'ятає останні: перший екран у межах одного оновлення цін однаковий для всіх.
type cardImages struct {
	mu     sync.Mutex
	recent []cardImage
}

type cardImage struct {
	key  string
	data []byte
}

const rememberedCards = 8

func (c *cardImages) render(card cards.Card) ([]byte, error) {
	key, err := json.Marshal(card)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, image := range c.recent {
		if image.key == string(key) {
			return image.data, nil
		}
	}
	data, err := card.Render()
	if err != nil {
		return nil, err
	}
	c.recent = append(c.recent, cardImage{key: string(key), data: data})
	if len(c.recent) > rememberedCards {
		c.recent = append([]cardImage(nil), c.recent[1:]...)
	}
	return data, nil
}
