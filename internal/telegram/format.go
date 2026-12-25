package telegram

import (
	"math"
	"strconv"
	"strings"
)

// Нерозривний пробіл не дає ціні розірватися між рядками на вузькому екрані.
const thousandsSpace = "\u00a0"

// priceDecimals визначає точність показу: від 1000 цілі числа, від 1 соті, нижче чотири знаки.
func priceDecimals(price float64) int {
	switch {
	case price >= 1000:
		return 0
	case price >= 1:
		return 2
	default:
		return 4
	}
}

// RoundPrice округлює ціну до вигляду, у якому її бачить користувач. Рівень на кнопці й поріг алерта збігаються.
func RoundPrice(price float64) float64 {
	scale := math.Pow10(priceDecimals(price))
	return math.Round(price*scale) / scale
}

func formatPrice(language string, price float64) string {
	// Точність беремо після округлення: 999.996 показуємо як 1 000, а не як 1000.00.
	price = RoundPrice(price)
	raw := strconv.FormatFloat(price, 'f', priceDecimals(price), 64)
	whole, fraction, hasFraction := strings.Cut(raw, ".")
	separator := thousandsSpace
	if language == "en" {
		separator = ","
	}
	var formatted strings.Builder
	for i, digit := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			formatted.WriteString(separator)
		}
		formatted.WriteRune(digit)
	}
	if hasFraction {
		formatted.WriteString("." + fraction)
	}
	return formatted.String()
}

// FormatUSD повертає ціну в доларах, наприклад $62 274.
func FormatUSD(language string, price float64) string {
	return "$" + formatPrice(language, price)
}

// FormatUAH повертає ціну в гривнях, наприклад 2 848 413 ₴.
func FormatUAH(language string, price float64) string {
	return formatPrice(language, price) + thousandsSpace + "₴"
}

// FormatChange повертає зміну ціни зі стрілкою: ▲ 1.84% або ▼ 0.62%.
func FormatChange(percent float64) string {
	magnitude := strconv.FormatFloat(math.Abs(percent), 'f', 2, 64) + "%"
	if magnitude == "0.00%" {
		return magnitude
	}
	return alertArrow(percent > 0) + thousandsSpace + magnitude
}

// FormatAlertPercent повертає знак і відсоток без зайвих нулів: +5%, −7.5%.
func FormatAlertPercent(percent float64) string {
	sign := "+"
	if percent < 0 {
		sign = "−"
	}
	return sign + trimPercent(math.Abs(percent)) + "%"
}

// FormatDistance повертає відсоток без знака й зайвих нулів: 3.7%.
func FormatDistance(percent float64) string { return trimPercent(math.Abs(percent)) + "%" }

// Ціна встигає зрушити між показом кнопки й натисканням, тому 4.98% показуємо як 5%.
func trimPercent(magnitude float64) string {
	scale := 10.0
	if magnitude < 1 || (magnitude > 99 && magnitude < 100) {
		// Дрібні відсотки не округлюємо до нуля, а падіння на 99.99% до неможливих 100%.
		scale = 100
	}
	return strconv.FormatFloat(math.Round(magnitude*scale)/scale, 'f', -1, 64)
}

func alertArrow(rising bool) string {
	if rising {
		return "▲"
	}
	return "▼"
}
