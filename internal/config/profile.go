package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"
)

const (
	DefaultKeywordProfile = "default"
	keywordProfileVersion = 1
)

type RuleAction string

const (
	RuleBoost     RuleAction = "boost"
	RulePenalty   RuleAction = "penalty"
	RuleWhitelist RuleAction = "whitelist"
	RuleBlacklist RuleAction = "blacklist"
)

// RegexRule is one validated and compiled regular-expression rule.
type RegexRule struct {
	Pattern string
	Action  RuleAction
	Weight  float64
	Regexp  *regexp.Regexp
}

// KeywordProfile is an immutable-by-convention parsed profile snapshot.
type KeywordProfile struct {
	Name       string
	Raw        string
	SHA256     string
	Whitelist  []string
	Blacklist  []string
	Boost      map[string]float64
	Penalty    map[string]float64
	Uploader   map[string]float64
	RegexRules []RegexRule
}

type profileWeight struct {
	Value   float64
	Present bool
}

func (w *profileWeight) UnmarshalTOML(value any) error {
	switch number := value.(type) {
	case int64:
		w.Value = float64(number)
	case float64:
		w.Value = number
	default:
		return fmt.Errorf("weight must be an integer or decimal, got %T", value)
	}
	w.Present = true
	return nil
}

type profileDocument struct {
	Version   int                      `toml:"version"`
	Whitelist []string                 `toml:"whitelist"`
	Blacklist []string                 `toml:"blacklist"`
	Boost     map[string]profileWeight `toml:"boost"`
	Penalty   map[string]profileWeight `toml:"penalty"`
	Uploader  map[string]profileWeight `toml:"uploader"`
	Regex     []profileRegexRule       `toml:"regex"`
}

type profileRegexRule struct {
	Pattern string        `toml:"pattern"`
	Action  string        `toml:"action"`
	Weight  profileWeight `toml:"weight"`
}

// ParseKeywordProfile strictly validates and compiles one complete TOML file.
func ParseKeywordProfile(name, raw string) (KeywordProfile, error) {
	canonical, err := CanonicalKeywordProfileName(name)
	if err != nil {
		return KeywordProfile{}, err
	}
	var document profileDocument
	metadata, err := toml.Decode(raw, &document)
	if err != nil {
		return KeywordProfile{}, fmt.Errorf("parse keyword profile %q: %w", canonical, err)
	}
	if undecoded := metadata.Undecoded(); len(undecoded) != 0 {
		return KeywordProfile{}, fmt.Errorf("keyword profile %q contains unknown fields: %v", canonical, undecoded)
	}
	if document.Version != keywordProfileVersion {
		return KeywordProfile{}, fmt.Errorf("keyword profile %q version must be %d", canonical, keywordProfileVersion)
	}

	whitelist, err := validateLiterals("whitelist", document.Whitelist)
	if err != nil {
		return KeywordProfile{}, err
	}
	blacklist, err := validateLiterals("blacklist", document.Blacklist)
	if err != nil {
		return KeywordProfile{}, err
	}
	boost, err := validateWeights("boost", document.Boost)
	if err != nil {
		return KeywordProfile{}, err
	}
	penalty, err := validateWeights("penalty", document.Penalty)
	if err != nil {
		return KeywordProfile{}, err
	}
	uploaders, err := validateWeights("uploader", document.Uploader)
	if err != nil {
		return KeywordProfile{}, err
	}
	rules := make([]RegexRule, 0, len(document.Regex))
	for index, source := range document.Regex {
		if source.Pattern == "" {
			return KeywordProfile{}, fmt.Errorf("regex rule %d pattern is required", index+1)
		}
		action := RuleAction(source.Action)
		switch action {
		case RuleBoost, RulePenalty:
			if !source.Weight.Present {
				return KeywordProfile{}, fmt.Errorf("regex rule %d action %q requires weight", index+1, action)
			}
			if err := validateWeight(fmt.Sprintf("regex rule %d weight", index+1), source.Weight.Value); err != nil {
				return KeywordProfile{}, err
			}
		case RuleWhitelist, RuleBlacklist:
			if source.Weight.Present {
				return KeywordProfile{}, fmt.Errorf("regex rule %d action %q must not provide weight", index+1, action)
			}
		default:
			return KeywordProfile{}, fmt.Errorf("regex rule %d has unknown action %q", index+1, source.Action)
		}
		compiled, compileErr := regexp.Compile(source.Pattern)
		if compileErr != nil {
			return KeywordProfile{}, fmt.Errorf("compile regex rule %d: %w", index+1, compileErr)
		}
		rules = append(rules, RegexRule{Pattern: source.Pattern, Action: action, Weight: source.Weight.Value, Regexp: compiled})
	}

	digest := sha256.Sum256([]byte(raw))
	return KeywordProfile{
		Name: canonical, Raw: raw, SHA256: hex.EncodeToString(digest[:]),
		Whitelist: whitelist, Blacklist: blacklist, Boost: boost, Penalty: penalty,
		Uploader: uploaders, RegexRules: rules,
	}, nil
}

// CanonicalKeywordProfileName accepts one safe filename stem and rejects paths
// and the user-facing .toml suffix.
func CanonicalKeywordProfileName(name string) (string, error) {
	if name == "" {
		return DefaultKeywordProfile, nil
	}
	canonical := name
	if strings.TrimSpace(canonical) != canonical {
		return "", fmt.Errorf("invalid keyword profile name %q", name)
	}
	if canonical == "." || canonical == ".." || strings.HasSuffix(canonical, ".") || strings.ContainsAny(canonical, `/\\`) || strings.EqualFold(filepath.Ext(canonical), ".toml") || reservedWindowsFilename(canonical) {
		return "", fmt.Errorf("invalid keyword profile name %q", name)
	}
	for _, r := range canonical {
		if unicode.IsControl(r) || unicode.IsSpace(r) || !(unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune("-_.", r)) {
			return "", fmt.Errorf("invalid keyword profile name %q", name)
		}
	}
	return canonical, nil
}

func reservedWindowsFilename(name string) bool {
	base := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	switch base {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		return true
	default:
		return false
	}
}

func validateLiterals(section string, source []string) ([]string, error) {
	result := make([]string, 0, len(source))
	for index, literal := range source {
		literal = strings.TrimSpace(literal)
		if literal == "" {
			return nil, fmt.Errorf("%s item %d must not be empty", section, index+1)
		}
		result = append(result, literal)
	}
	return result, nil
}

func validateWeights(section string, source map[string]profileWeight) (map[string]float64, error) {
	result := make(map[string]float64, len(source))
	for literal, weight := range source {
		canonical := strings.TrimSpace(literal)
		if canonical == "" {
			return nil, fmt.Errorf("%s keyword must not be empty", section)
		}
		if !weight.Present {
			return nil, fmt.Errorf("%s weight for %q is required", section, literal)
		}
		if err := validateWeight(fmt.Sprintf("%s weight for %q", section, literal), weight.Value); err != nil {
			return nil, err
		}
		if _, duplicate := result[canonical]; duplicate {
			return nil, fmt.Errorf("%s contains duplicate keyword %q after trimming", section, canonical)
		}
		result[canonical] = weight.Value
	}
	return result, nil
}

func validateWeight(label string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 || value > 100 {
		return fmt.Errorf("%s must be finite and satisfy 0 < weight <= 100", label)
	}
	return nil
}

// ReadKeywordProfile reads one profile from the resolved filesystem location.
func ReadKeywordProfile(paths Paths, name string) (string, error) {
	canonical, err := CanonicalKeywordProfileName(name)
	if err != nil {
		return "", err
	}
	payload, err := os.ReadFile(filepath.Join(paths.ProfilesDir, canonical+".toml"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("keyword profile %q does not exist", canonical)
		}
		return "", fmt.Errorf("read keyword profile %q: %w", canonical, err)
	}
	return string(payload), nil
}

// EmbeddedDefaultKeywordProfile returns a caller-owned copy of default.toml.
func EmbeddedDefaultKeywordProfile() (string, error) {
	payload, err := defaultProfiles.ReadFile("defaults/default.toml")
	if err != nil {
		return "", err
	}
	return string(payload), nil
}
