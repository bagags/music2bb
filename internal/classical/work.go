// Package classical contains shared, presentation-independent helpers for
// reasoning about classical works and movement-scoped titles.
package classical

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	catalogue "github.com/bagags/classical-catalogue-id-parser"
)

var (
	separatedMovementPattern = regexp.MustCompile(`(?i)(?:^|[:;,/\(\[\-–—])\s*([ivxlcdm]+|[1-9][0-9]?)\s*[\.、:\)\]]`)
	namedMovementPattern     = regexp.MustCompile(`(?i)\b(?:movement|movt|mvt)\.?\s*([ivxlcdm]+|[1-9][0-9]?)\b|\b([1-9][0-9]?)(?:st|nd|rd|th)\s+movement\b`)
	chineseMovementPattern   = regexp.MustCompile(`第\s*([一二三四五六七八九十百]+|[1-9][0-9]?)\s*乐章`)
)

var completeWorkMarkers = []string{
	"complete", "complete recording", "full symphony", "full recording", "entire",
	"完整版", "全曲", "全乐章", "完整演奏",
}

// WorkKey returns the stable normalized catalogue identity in text.
func WorkKey(text string) (string, bool) {
	references := catalogue.Parse(text)
	if len(references) == 0 {
		return "", false
	}
	keys := make([]string, 0, len(references))
	seen := make(map[string]struct{}, len(references))
	for _, reference := range references {
		key := reference.Symbol + "\x00" + reference.Marker + "\x00" + reference.Identifier
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return strings.Join(keys, "\x01"), true
}

// MovementCompatible reports whether a catalogue-matched candidate is either
// work-wide or explicitly names the source movement. It rejects, for example,
// a K. 550 first-movement upload for the source's second movement.
func MovementCompatible(sourceTitle, candidateTitle string) bool {
	if !catalogue.SharedReference(sourceTitle, candidateTitle) || WholeWorkTitle(candidateTitle) {
		return catalogue.SharedReference(sourceTitle, candidateTitle)
	}
	sourceMovements := MovementNumbers(sourceTitle)
	candidateMovements := MovementNumbers(candidateTitle)
	if len(sourceMovements) != 1 || len(candidateMovements) != 1 {
		return true
	}
	return sourceMovements[0] == candidateMovements[0]
}

// WholeWorkTitle reports whether a title has no single-movement cue, names
// multiple movements, or explicitly describes itself as complete.
func WholeWorkTitle(title string) bool {
	lower := strings.ToLower(title)
	for _, marker := range completeWorkMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return len(MovementNumbers(title)) != 1
}

// MovementNumbers returns distinct movement ordinals found after the first
// catalogue reference. Symphony/work numbers before the catalogue reference
// therefore cannot be mistaken for movements.
func MovementNumbers(text string) []int {
	matches := catalogue.ParseMatches(text)
	if len(matches) == 0 {
		return nil
	}
	suffix := text[matches[0].End:]
	numbers := make(map[int]struct{})
	for _, match := range separatedMovementPattern.FindAllStringSubmatch(suffix, -1) {
		addMovementNumber(numbers, match[1])
	}
	for _, match := range namedMovementPattern.FindAllStringSubmatch(suffix, -1) {
		value := match[1]
		if value == "" {
			value = match[2]
		}
		addMovementNumber(numbers, value)
	}
	for _, match := range chineseMovementPattern.FindAllStringSubmatch(suffix, -1) {
		addMovementNumber(numbers, match[1])
	}
	result := make([]int, 0, len(numbers))
	for number := range numbers {
		result = append(result, number)
	}
	sort.Ints(result)
	return result
}

func addMovementNumber(numbers map[int]struct{}, value string) {
	number, ok := parseMovementNumber(value)
	if ok && number > 0 && number <= 100 {
		numbers[number] = struct{}{}
	}
}

func parseMovementNumber(value string) (int, bool) {
	value = strings.TrimSpace(strings.ToUpper(value))
	if number, err := strconv.Atoi(value); err == nil {
		return number, true
	}
	if number, ok := parseChineseNumber(value); ok {
		return number, true
	}
	values := map[rune]int{'I': 1, 'V': 5, 'X': 10, 'L': 50, 'C': 100, 'D': 500, 'M': 1000}
	total, previous := 0, 0
	for index := len(value) - 1; index >= 0; index-- {
		current, ok := values[rune(value[index])]
		if !ok {
			return 0, false
		}
		if current < previous {
			total -= current
		} else {
			total += current
			previous = current
		}
	}
	return total, total > 0
}

func parseChineseNumber(value string) (int, bool) {
	digits := map[rune]int{'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	if value == "十" {
		return 10, true
	}
	parts := strings.Split(value, "十")
	if len(parts) == 2 {
		tens := 1
		if parts[0] != "" {
			parsed, ok := digits[[]rune(parts[0])[0]]
			if !ok {
				return 0, false
			}
			tens = parsed
		}
		ones := 0
		if parts[1] != "" {
			parsed, ok := digits[[]rune(parts[1])[0]]
			if !ok {
				return 0, false
			}
			ones = parsed
		}
		return tens*10 + ones, true
	}
	runes := []rune(value)
	if len(runes) == 1 {
		number, ok := digits[runes[0]]
		return number, ok
	}
	return 0, false
}
