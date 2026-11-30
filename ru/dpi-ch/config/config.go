package config

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
)

type Config struct {
	Path      string `mapstructure:"-"`
	CreateErr error  `mapstructure:"-"`
	Debug     bool   `mapstructure:"debug"`
	DataDir   string `mapstructure:"data-dir"`

	WebUi struct {
		Port int `mapstructure:"port"`
	} `mapstructure:"webui"`

	Checkers struct {
		CidrWhitelist struct {
			Timeout     time.Duration `mapstructure:"timeout"`
			Whitelisted []string      `mapstructure:"whitelisted"`
			Regular     []string      `mapstructure:"regular"`
		} `mapstructure:"cidrwhitelist"`

		Webhost struct {
			Sections               []WebhostSection  `mapstructure:"sections"`
			Workers                int               `mapstructure:"workers"`
			FarmTimeout            time.Duration     `mapstructure:"farm-timeout"`
			TcpConnTimeout         time.Duration     `mapstructure:"tcp-conn-timeout"`
			TlsHandshakeTimeout    time.Duration     `mapstructure:"tls-handshake-timeout"`
			TcpReadTimeout         time.Duration     `mapstructure:"tcp-read-timeout"`
			TcpWriteTimeout        time.Duration     `mapstructure:"tcp-write-timeout"`
			TcpWriteBuf            int               `mapstructure:"tcp-write-buf"`
			TcpReadBuf             int               `mapstructure:"tcp-read-buf"`
			Tcp1620nBytes          int               `mapstructure:"tcp1620-n-bytes"`
			SiberianFingerprint    string            `mapstructure:"siberian-fingerprint"`
			TableMaxVisibleRows    int               `mapstructure:"table-max-visible-rows"`
			HttpStaticHeaders      map[string]string `mapstructure:"http-static-headers"`
			ExcludeDefaultSections bool              `mapstructure:"exclude-default-sections"`
		} `mapstructure:"webhost"`

		Dns struct {
			TableMaxVisibleRows int `mapstructure:"table-max-visible-rows"`

			Leak struct {
				Timeout      time.Duration `mapstructure:"timeout"`
				Times        int           `mapstructure:"times"`
				Workers      int           `mapstructure:"workers"`
				ParentDomain string        `mapstructure:"parent-domain"`
				LabelLen     int           `mapstructure:"label-len"`
				LabelAlpha   string        `mapstructure:"label-alpha"`
			} `mapstructure:"leak"`

			Resolve struct {
				CheckSystem bool `mapstructure:"check-system"`

				PlainOpt struct {
					QueryTimeout    time.Duration `mapstructure:"query-timeout"`
					ProviderTimeout time.Duration `mapstructure:"provider-timeout"`
					Workers         int           `mapstructure:"workers"`
				} `mapstructure:"plain-opt"`

				DohOpt struct {
					QueryTimeout      time.Duration     `mapstructure:"query-timeout"`
					ProviderTimeout   time.Duration     `mapstructure:"provider-timeout"`
					Workers           int               `mapstructure:"workers"`
					Path              string            `mapstructure:"path"`
					HttpStaticHeaders map[string]string `mapstructure:"http-static-headers"`
				} `mapstructure:"doh-opt"`

				Whoami struct {
					Host string `mapstructure:"host"`
				} `mapstructure:"whoami"`

				Targets   []DnsTarget   `mapstructure:"targets"`
				Providers []DnsProvider `mapstructure:"providers"`
			} `mapstructure:"resolve"`
		} `mapstructure:"dns"`

		Whoami struct {
			Timeout time.Duration `mapstructure:"timeout"`
		} `mapstructure:"whoami"`
	} `mapstructure:"checkers"`

	All struct {
		Format   string   `mapstructure:"format"`
		Checkers []string `mapstructure:"checkers"`
		TsFormat string   `mapstructure:"ts-format"`
		Prefix   string   `mapstructure:"prefix"`
		AutoExit bool     `mapstructure:"auto-exit"`
		Flag     bool     `mapstructure:"-"`
	} `mapstructure:"all"`

	WebhostFarm struct {
		Workers             int           `mapstructure:"workers"`
		TcpConnTimeout      time.Duration `mapstructure:"tcp-conn-timeout"`
		TlsHandshakeTimeout time.Duration `mapstructure:"tls-handshake-timeout"`
	} `mapstructure:"webhostfarm"`

	Subnetfilter struct {
		Workers int `mapstructure:"workers"`
	} `mapstructure:"subnetfilter"`

	InetLookup struct {
		StartupTimeout time.Duration `mapstructure:"startup-timeout"`
		UpdatesEnabled bool          `mapstructure:"updates-enabled"`
		UpdatePeriod   time.Duration `mapstructure:"update-period"`
		UpdateTimeout  time.Duration `mapstructure:"update-timeout"`
		MailApiUrl     string        `mapstructure:"mail-api-url"`
		RipeApiUrl     string        `mapstructure:"ripe-api-url"`
		YandexApiUrl   string        `mapstructure:"yandex-api-url"`
	} `mapstructure:"inetlookup"`

	InetLookupGeoliteCsv GeoliteCsvPaths `mapstructure:"inetlookup-geolitecsv"`

	InetUtil struct {
		Iface          string            `mapstructure:"iface"`
		Fingerprint    string            `mapstructure:"fingerprint"`
		KeyLogPath     string            `mapstructure:"key-log-path"`
		BrowserHeaders map[string]string `mapstructure:"browser-headers"`
	} `mapstructure:"inetutil"`

	Updater struct {
		Enabled               bool          `mapstructure:"enabled"`
		Period                time.Duration `mapstructure:"period"`
		Timeout               time.Duration `mapstructure:"timeout"`
		SelfTsFile            string        `mapstructure:"self-ts-file"`
		InetLookupTsFile      string        `mapstructure:"inetlookup-ts-file"`
		ForceUpdate           bool          `mapstructure:"-"`
		ForceInetLookupUpdate bool          `mapstructure:"-"`

		Geolite struct {
			Dir    string             `mapstructure:"dir"`
			Owner  string             `mapstructure:"owner"`
			Repo   string             `mapstructure:"repo"`
			Branch string             `mapstructure:"branch"`
			Asn    GeoliteFileMapping `mapstructure:"cidr-as"`
			Region GeoliteFileMapping `mapstructure:"cidr-country"`
			Names  GeoliteFileMapping `mapstructure:"geonameid-country"`
		} `mapstructure:"geolite"`

		Self struct {
			Owner string `mapstructure:"owner"`
			Repo  string `mapstructure:"repo"`
		} `mapstructure:"self"`
	} `mapstructure:"updater"`
}

type GeoliteCsvPaths struct {
	Asn    string `mapstructure:"cidr-as"`
	Region string `mapstructure:"cidr-country"`
	Names  string `mapstructure:"geonameid-country"`
}

type GeoliteFileMapping struct {
	From string `mapstructure:"from"`
	To   string `mapstructure:"to"`
}

type DnsTarget struct {
	Host   string `mapstructure:"host"`
	Filter string `mapstructure:"filter"`
}

type DnsProvider struct {
	Name  string           `mapstructure:"name"`
	Plain DnsProviderHosts `mapstructure:"plain"`
	DoH   DnsProviderHosts `mapstructure:"doh"`
}

type DnsProviderHosts struct {
	Filter string   `mapstructure:"filter"`
	Hosts  []string `mapstructure:"hosts"`
}

type WebhostSection struct {
	Name    string          `mapstructure:"name"`
	Desc    string          `mapstructure:"desc"`
	Default bool            `mapstructure:"default"`
	Targets []WebhostTarget `mapstructure:"targets"`
}

type WebhostTarget struct {
	Name           string `mapstructure:"name"`
	Filter         string `mapstructure:"filter"`
	Count          int    `mapstructure:"count"`
	Port           int    `mapstructure:"port"`
	Host           string `mapstructure:"host"`
	Sni            string `mapstructure:"sni"`
	Tcp1620skip    bool   `mapstructure:"tcp1620-skip"`
	SiberianSkip   bool   `mapstructure:"siberian-skip"`
	RandomHostname bool   `mapstructure:"random-hostname"`
}

var (
	active atomic.Pointer[Config]

	//go:embed default.yaml
	defaultConfigRaw []byte

	//go:embed template.yaml
	userTemplate []byte
)

func init() {
	active.Store(new(Config))
}

// Get returns the active read-only configuration.
func Get() *Config {
	return active.Load()
}

func Load(file string, all, forceUpdate, forceInetLookupUpdate bool) error {
	loaded, err := readConfig(file, file == "")
	if err != nil {
		return err
	}
	loaded.All.Flag = all
	loaded.Updater.ForceUpdate = forceUpdate
	loaded.Updater.ForceInetLookupUpdate = forceInetLookupUpdate
	active.Store(loaded)
	return nil
}

func readConfig(file string, createDefault bool) (*Config, error) {
	if file == "" {
		var err error
		file, err = defaultConfigPath()
		if err != nil {
			return nil, err
		}
	}
	file, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Config, error) {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}

	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(bytes.NewReader(defaultConfigRaw)); err != nil {
		return fail(err)
	}

	var defSec []WebhostSection
	if err := v.UnmarshalKey("checkers.webhost.sections", &defSec); err != nil {
		return fail(err)
	}

	userRaw, err := os.ReadFile(file)
	var createErr error
	if createDefault && (errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)) {
		var created bool
		created, createErr = createConfig(file)
		err = nil
		if createErr == nil && !created {
			userRaw, err = os.ReadFile(file)
			if errors.Is(err, os.ErrNotExist) {
				createErr, err = err, nil
			}
		}
	}
	if err != nil {
		return fail(err)
	}

	var hasUserSections bool
	if userRaw != nil {
		userV := viper.New()
		userV.SetConfigType("yaml")
		if err := userV.ReadConfig(bytes.NewReader(userRaw)); err != nil {
			return fail(err)
		}
		hasUserSections = userV.IsSet("checkers.webhost.sections")
		if err := v.MergeConfig(bytes.NewReader(userRaw)); err != nil {
			return fail(err)
		}
	}

	rejectFloatToInt := func(from, to reflect.Type, data any) (any, error) {
		if (from.Kind() == reflect.Float32 || from.Kind() == reflect.Float64) &&
			to.Kind() >= reflect.Int && to.Kind() <= reflect.Uint64 {
			return nil, fmt.Errorf("expected integer, got %v", data)
		}
		return data, nil
	}
	var cfg Config
	if err := v.Unmarshal(&cfg, func(dc *mapstructure.DecoderConfig) {
		dc.WeaklyTypedInput = false
		dc.DecodeHook = mapstructure.ComposeDecodeHookFunc(rejectFloatToInt, dc.DecodeHook)
	}); err != nil {
		return fail(err)
	}

	if !hasUserSections && cfg.Checkers.Webhost.ExcludeDefaultSections {
		cfg.Checkers.Webhost.Sections = nil
	} else if hasUserSections && !cfg.Checkers.Webhost.ExcludeDefaultSections {
		cfg.Checkers.Webhost.Sections = append(defSec, cfg.Checkers.Webhost.Sections...)
	}

	if err := validateConfig(&cfg); err != nil {
		return fail(err)
	}
	if err := cfg.resolvePaths(filepath.Dir(file)); err != nil {
		return fail(err)
	}
	cfg.Path = file
	cfg.CreateErr = createErr
	return &cfg, nil
}

func createConfig(file string) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return false, err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, writeErr := f.Write(userTemplate)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return false, errors.Join(err, os.Remove(file))
	}
	return true, nil
}
