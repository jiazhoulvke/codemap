// Package config loads settings with priority: flag > env > yaml > default.
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// DefaultDepDepth is the default maximum import-graph distance indexed for
// dependencies. A negative value in a directly-constructed Config is treated
// as unset and normalized to this default; zero means "workspace only"
// (no dependency layers), equivalent to --no-index-deps for depth purposes.
const DefaultDepDepth = 10

// Config holds all runtime settings used by the CLI commands.
type Config struct {
	Root             string
	IndexPath        string
	BuildTags        string
	Jobs             int
	CaseSensitive    bool
	Fuzzy            bool
	Regex            bool
	Kind             string
	Limit            int
	JSON             bool
	Full             bool
	IndexDeps        bool
	DepDepth         int
	Language         string
	LanguageExplicit bool
	Precise          bool
	USN              bool // use NTFS USN Journal for change detection (Windows, admin)
}

func setDefaults(v *viper.Viper) {
	v.SetDefault("root", ".")
	v.SetDefault("index_path", ".codemap/index.db")
	v.SetDefault("build_tags", "")
	v.SetDefault("jobs", 0)
	v.SetDefault("case_sensitive", false)
	v.SetDefault("fuzzy", false)
	v.SetDefault("regex", false)
	v.SetDefault("kind", "")
	v.SetDefault("limit", 100)
	v.SetDefault("json", false)
	v.SetDefault("full", false)
	v.SetDefault("index_deps", true)
	v.SetDefault("dep_depth", DefaultDepDepth)
	v.SetDefault("language", "go")
	v.SetDefault("precise", false)
	v.SetDefault("usn", false)
}

// LanguageOf returns the effective language name, normalizing the zero value
// of directly-constructed Config structs to the default "go".
func LanguageOf(cfg *Config) string {
	if cfg.Language == "" {
		return "go"
	}
	return cfg.Language
}

// DepDepthOf returns the effective depth limit. Negative values (the zero
// value of directly-constructed Config) mean "unset" and normalize to the
// CLI default; zero intentionally means "workspace only".
func DepDepthOf(cfg *Config) int {
	if cfg.DepDepth < 0 {
		return DefaultDepDepth
	}
	return cfg.DepDepth
}

// explicitlySet reports whether a key came from a flag, an environment
// variable, or the config file (as opposed to a viper default).
func explicitlySet(v *viper.Viper, flags *pflag.FlagSet, key string) bool {
	if v.InConfig(key) {
		return true
	}
	if val, ok := os.LookupEnv("CODEMAP_" + strings.ToUpper(strings.ReplaceAll(key, "-", "_"))); ok && val != "" {
		return true
	}
	if flags != nil {
		if f := flags.Lookup(strings.ReplaceAll(key, "_", "-")); f != nil && f.Changed {
			return true
		}
	}
	return false
}

// Load reads configuration from .codemap.yaml, CODEMAP_* environment
// variables and command line flags. Explicitly changed flags win over env,
// which wins over the config file, which wins over defaults.
func Load(flags *pflag.FlagSet) (*Config, error) {
	v := viper.New()
	v.SetConfigName(".codemap")
	v.SetConfigType("yaml")
	v.AddConfigPath(".")
	v.SetEnvPrefix("CODEMAP")
	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	setDefaults(v)

	if flags != nil {
		flags.VisitAll(func(f *pflag.Flag) {
			key := strings.ReplaceAll(f.Name, "-", "_")
			_ = v.BindPFlag(key, f)
		})
	}

	if err := v.ReadInConfig(); err != nil {
		if _, notFound := err.(viper.ConfigFileNotFoundError); !notFound {
			return nil, err
		}
	}

	cfg := &Config{
		Root:          v.GetString("root"),
		IndexPath:     v.GetString("index_path"),
		BuildTags:     v.GetString("build_tags"),
		Jobs:          v.GetInt("jobs"),
		CaseSensitive: v.GetBool("case_sensitive"),
		Fuzzy:         v.GetBool("fuzzy"),
		Regex:         v.GetBool("regex"),
		Kind:          v.GetString("kind"),
		Limit:         v.GetInt("limit"),
		JSON:          v.GetBool("json"),
		Full:          v.GetBool("full"),
		IndexDeps:     v.GetBool("index_deps"),
		DepDepth:      v.GetInt("dep_depth"),
		Language:      v.GetString("language"),
		Precise:       v.GetBool("precise"),
		USN:           v.GetBool("usn"),
	}
	// Backward compatibility: users configured `plugin: typescript` or
	// CODEMAP_PLUGIN before the flag was renamed to --language. Honour the old
	// key when the new one was not explicitly set.
	langExplicit := explicitlySet(v, flags, "language")
	if !langExplicit && explicitlySet(v, flags, "plugin") {
		cfg.Language = v.GetString("plugin")
		langExplicit = true
	}
	cfg.LanguageExplicit = langExplicit
	// --no-index-deps is the explicit inverse of --index-deps. When supplied
	// it always wins: --no-index-deps=true disables deps and
	// --no-index-deps=false re-enables them even if a config file said false.
	if flags != nil {
		noFlag := flags.Lookup("no-index-deps")
		yesFlag := flags.Lookup("index-deps")
		if noFlag != nil && noFlag.Changed {
			no, err := flags.GetBool("no-index-deps")
			if err != nil {
				return nil, err
			}
			// Both flags explicitly set with contradictory values is a user
			// error; fail fast rather than silently picking one.
			if yesFlag != nil && yesFlag.Changed {
				yes, err := flags.GetBool("index-deps")
				if err != nil {
					return nil, err
				}
				if yes == no {
					return nil, fmt.Errorf("--index-deps=%t (deps=%t) conflicts with --no-index-deps=%t (deps=%t)",
						yes, yes, no, !no)
				}
			}
			cfg.IndexDeps = !no
		}
	}
	return cfg, nil
}
