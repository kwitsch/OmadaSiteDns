// Package config reads the settings of the service from the environment and from Docker secrets.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/knadh/koanf/providers/env/v2"
	"github.com/knadh/koanf/v2"

	"github.com/kwitsch/OmadaSiteDns/internal/hostname"
)

const prefix = "OSD_"

// Config holds all settings. The koanf tags name the environment variables:
// site.url is OSD_SITE_URL.
type Config struct {
	Verbose    int        `koanf:"verbose"`
	Site       Site       `koanf:"site"`
	Crawler    Crawler    `koanf:"crawler"`
	Server     Server     `koanf:"server"`
	Logger     Logger     `koanf:"logger"`
	Prometheus Prometheus `koanf:"prometheus"`
}

// Site is the Omada site and the login for its controller: an API key, a client ID with its secret
// or a user name with its password. The first two are credentials of the Open API.
type Site struct {
	URL          string `koanf:"url"`
	Site         string `koanf:"site"`
	APIKey       string `koanf:"apikey"`
	ClientID     string `koanf:"clientid"`
	ClientSecret string `koanf:"clientsecret"`
	Username     string `koanf:"username"`
	Password     string `koanf:"password"`
	SkipVerify   bool   `koanf:"skipverify"`
}

// OpenAPI reports whether the login is a credential of the Open API.
func (s Site) OpenAPI() bool {
	return s.APIKey != "" || s.ClientID != ""
}

// validateLogin checks that exactly one of the logins is set, and that it is complete.
func (s Site) validateLogin() error {
	var logins int

	var errs []error

	for _, login := range [][]struct{ name, value string }{
		{{"SITE_APIKEY", s.APIKey}},
		{{"SITE_CLIENTID", s.ClientID}, {"SITE_CLIENTSECRET", s.ClientSecret}},
		{{"SITE_USERNAME", s.Username}, {"SITE_PASSWORD", s.Password}},
	} {
		var missing []error

		for _, v := range login {
			if v.value == "" {
				missing = append(missing, fmt.Errorf("%s%s is not set", prefix, v.name))
			}
		}

		if len(missing) < len(login) {
			logins++

			errs = append(errs, missing...)
		}
	}

	if logins != 1 {
		return fmt.Errorf("exactly one login is needed: %[1]sSITE_APIKEY, %[1]sSITE_CLIENTID with %[1]sSITE_CLIENTSECRET "+
			"or %[1]sSITE_USERNAME with %[1]sSITE_PASSWORD", prefix)
	}

	return errors.Join(errs...)
}

// Crawler configures how often the controller is asked and how names are built.
type Crawler struct {
	HostInterval    time.Duration     `koanf:"hostintervall"`
	NetworkInterval time.Duration     `koanf:"networkintervall"`
	Converters      map[int]Converter `koanf:"converters"`
	Network         map[int]Network   `koanf:"network"`
	Host            map[int]Host      `koanf:"host"`
}

// Converter replaces every match of a regular expression in a client name.
type Converter struct {
	Regex      string `koanf:"regex"`
	Substitute string `koanf:"substitute"`
}

// Network replaces the domain of the network with this name.
type Network struct {
	Name   string `koanf:"name"`
	Domain string `koanf:"domain"`
}

// Host is a host with a fixed address, which takes precedence over what the controller reports.
type Host struct {
	Name string `koanf:"name"`
	IP   string `koanf:"ip"`
}

// Server configures the DNS server.
type Server struct {
	TTL time.Duration `koanf:"ttl"`
	UDP bool          `koanf:"udp"`
	TCP bool          `koanf:"tcp"`
}

// Logger configures the optional query log in InfluxDB. It is disabled without a URL.
type Logger struct {
	URL    string `koanf:"url"`
	Token  string `koanf:"token"`
	Org    string `koanf:"org"`
	Bucket string `koanf:"bucket"`
}

// Prometheus configures the optional metrics endpoint.
type Prometheus struct {
	Enable bool `koanf:"enable"`
}

// Enabled reports whether queries are logged.
func (l Logger) Enabled() bool {
	return l.URL != ""
}

// Load reads the settings from environ, which has the format of os.Environ, and from the
// files in secrets that are named like the variables. A secret replaces a variable.
func Load(environ []string, secrets fs.FS) (*Config, error) {
	files, err := readSecrets(secrets)
	if err != nil {
		return nil, fmt.Errorf("read secrets: %w", err)
	}

	k := koanf.New(".")

	for _, source := range [][]string{environ, files} {
		provider := env.Provider(".", env.Opt{
			Prefix:      prefix,
			EnvironFunc: func() []string { return source },
			TransformFunc: func(key, value string) (string, any) {
				// An empty variable counts as unset, as in a compose file with ${VAR:-}.
				if strings.TrimSpace(value) == "" {
					return "", nil
				}

				return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(key, prefix)), "_", "."), value
			},
		})
		if err := k.Load(provider, nil); err != nil {
			return nil, fmt.Errorf("read environment: %w", err)
		}
	}

	c := Config{
		Crawler: Crawler{HostInterval: 5 * time.Minute, NetworkInterval: time.Hour},
		Server:  Server{TTL: 5 * time.Minute, UDP: true, TCP: true},
	}
	if err := k.Unmarshal("", &c); err != nil {
		return nil, fmt.Errorf("parse %s* environment variables: %w", prefix, err)
	}

	if err := c.validate(); err != nil {
		return nil, err
	}

	return &c, nil
}

// readSecrets returns the secrets with the prefix in the format of os.Environ.
func readSecrets(secrets fs.FS) ([]string, error) {
	// Without secrets there is no directory.
	entries, err := fs.ReadDir(secrets, ".")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var variables []string

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}

		content, err := fs.ReadFile(secrets, entry.Name())
		if err != nil {
			return nil, err
		}

		variables = append(variables, entry.Name()+"="+strings.TrimSpace(string(content)))
	}

	return variables, nil
}

func (c *Config) validate() error {
	required := map[string]string{"SITE_URL": c.Site.URL}
	if c.Logger.Enabled() {
		required["LOGGER_TOKEN"] = c.Logger.Token
		required["LOGGER_ORG"] = c.Logger.Org
		required["LOGGER_BUCKET"] = c.Logger.Bucket
	}

	var errs []error

	for _, name := range slices.Sorted(maps.Keys(required)) {
		if required[name] == "" {
			errs = append(errs, fmt.Errorf("%s%s is not set", prefix, name))
		}
	}

	if err := c.Site.validateLogin(); err != nil {
		errs = append(errs, err)
	}

	if !c.Server.UDP && !c.Server.TCP {
		errs = append(errs, fmt.Errorf("%sSERVER_UDP and %sSERVER_TCP are both disabled", prefix, prefix))
	}

	if c.Server.TTL < 0 || c.Server.TTL > math.MaxInt32*time.Second {
		errs = append(errs, fmt.Errorf("%sSERVER_TTL: %s is out of range", prefix, c.Server.TTL))
	}

	if c.Crawler.HostInterval <= 0 || c.Crawler.NetworkInterval <= 0 {
		errs = append(errs, fmt.Errorf("%sCRAWLER_HOSTINTERVALL and %sCRAWLER_NETWORKINTERVALL must be positive", prefix, prefix))
	}

	for n, converter := range c.Crawler.Converters {
		if _, err := regexp.Compile(converter.Regex); err != nil {
			errs = append(errs, fmt.Errorf("%sCRAWLER_CONVERTERS_%d_REGEX: %w", prefix, n, err))
		}

		if !hostname.ValidSubstitute(converter.Substitute) {
			errs = append(errs, fmt.Errorf("%sCRAWLER_CONVERTERS_%d_SUBSTITUTE: %q has no valid character", prefix, n, converter.Substitute))
		}
	}

	for n, network := range c.Crawler.Network {
		if !hostname.Valid(hostname.NormalizeDomain(network.Domain)) {
			errs = append(errs, fmt.Errorf("%sCRAWLER_NETWORK_%d_DOMAIN: %q is not a valid domain", prefix, n, network.Domain))
		}
	}

	return errors.Join(append(errs, c.Crawler.validateHosts()...)...)
}

// validateHosts checks the hosts with a fixed address. A second name for an address would make its PTR answer ambiguous.
func (c Crawler) validateHosts() []error {
	var errs []error

	numbers := make(map[netip.Addr]int, len(c.Host))

	for _, n := range slices.Sorted(maps.Keys(c.Host)) {
		if c.Host[n].Name == "" {
			errs = append(errs, fmt.Errorf("%sCRAWLER_HOST_%d_NAME is not set", prefix, n))
		}

		addr, err := netip.ParseAddr(c.Host[n].IP)
		if err != nil || !addr.Is4() {
			errs = append(errs, fmt.Errorf("%sCRAWLER_HOST_%d_IP: %q is not an IPv4 address", prefix, n, c.Host[n].IP))

			continue
		}

		if first, ok := numbers[addr]; ok {
			errs = append(errs, fmt.Errorf("%sCRAWLER_HOST_%d_IP: %s is already the address of host %d", prefix, n, addr, first))

			continue
		}

		numbers[addr] = n
	}

	return errs
}
