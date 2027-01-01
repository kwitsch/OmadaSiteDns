package config

import (
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

var required = []string{"OSD_SITE_URL=https://192.0.2.2", "OSD_SITE_USERNAME=api", "OSD_SITE_PASSWORD=p=1"}

func defaults() Config {
	return Config{
		Site:    Site{URL: "https://192.0.2.2", Username: "api", Password: "p=1"},
		Crawler: Crawler{HostInterval: 5 * time.Minute, NetworkInterval: time.Hour},
		Server:  Server{TTL: 5 * time.Minute, UDP: true, TCP: true},
	}
}

func TestDefaults(t *testing.T) {
	for name, environ := range map[string][]string{
		"unset": required,
		"empty": append([]string{"OSD_SERVER_UDP=", "OSD_SERVER_TTL= ", "OSD_VERBOSE=", "OTHER=1"}, required...),
	} {
		got, err := Load(environ, fstest.MapFS{})
		if err != nil {
			t.Fatal(err)
		}

		if want := defaults(); !reflect.DeepEqual(*got, want) {
			t.Errorf("%s: got %+v, want %+v", name, *got, want)
		}
	}
}

func TestAllVariables(t *testing.T) {
	got, err := Load(append([]string{
		"OSD_VERBOSE=2", "OSD_SITE_SITE=Home", "OSD_SITE_SKIPVERIFY=True",
		"OSD_SERVER_TTL=90s", "OSD_SERVER_UDP=False", "OSD_SERVER_TCP=true",
		"OSD_CRAWLER_HOSTINTERVALL=1m", "OSD_CRAWLER_NETWORKINTERVALL=2h",
		"OSD_CRAWLER_CONVERTERS_1_REGEX=ü", "OSD_CRAWLER_CONVERTERS_1_SUBSTITUTE=ue",
		"OSD_CRAWLER_CONVERTERS_12_REGEX=(a)=", "OSD_CRAWLER_CONVERTERS_12_SUBSTITUTE=${1}",
		"OSD_CRAWLER_NETWORK_0_NAME=LAN", "OSD_CRAWLER_NETWORK_0_DOMAIN=Local.",
		"OSD_CRAWLER_HOST_1_NAME=DNS Node 1", "OSD_CRAWLER_HOST_1_IP=192.0.2.51",
		"OSD_LOGGER_URL=http://influx", "OSD_LOGGER_TOKEN=t", "OSD_LOGGER_ORG=o", "OSD_LOGGER_BUCKET=b",
		"OSD_PROMETHEUS_ENABLE=True",
	}, required...), fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}

	want := defaults()
	want.Verbose = 2
	want.Site.Site = "Home"
	want.Site.SkipVerify = true
	want.Server = Server{TTL: 90 * time.Second, TCP: true}
	want.Crawler = Crawler{
		HostInterval:    time.Minute,
		NetworkInterval: 2 * time.Hour,
		Converters:      map[int]Converter{1: {Regex: "ü", Substitute: "ue"}, 12: {Regex: "(a)=", Substitute: "${1}"}},
		Network:         map[int]Network{0: {Name: "LAN", Domain: "Local."}},
		Host:            map[int]Host{1: {Name: "DNS Node 1", IP: "192.0.2.51"}},
	}
	want.Prometheus = Prometheus{Enable: true}
	want.Logger = Logger{URL: "http://influx", Token: "t", Org: "o", Bucket: "b"}

	if !reflect.DeepEqual(*got, want) {
		t.Errorf("got %+v, want %+v", *got, want)
	}
}

func TestSecretsReplaceVariables(t *testing.T) {
	got, err := Load(append([]string{"OSD_SITE_SITE=Home"}, required...), fstest.MapFS{
		"OSD_SITE_PASSWORD": {Data: []byte("secret\n")},
		"OSD_site_username": {Data: []byte("user")},
		"OSD_SITE_SITE":     {Data: []byte("\n")}, // empty
		"OTHER":             {Data: []byte("x")},
		"OSD_VERBOSE":       {Mode: fs.ModeDir},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := defaults()
	want.Site.Username, want.Site.Password, want.Site.Site = "user", "secret", "Home"

	if !reflect.DeepEqual(*got, want) {
		t.Errorf("got %+v, want %+v", *got, want)
	}
}

func TestLogins(t *testing.T) {
	for _, test := range []struct {
		environ, err string
		openAPI      bool
	}{
		{environ: "OSD_SITE_APIKEY=k", openAPI: true},
		{environ: "OSD_SITE_CLIENTID=i OSD_SITE_CLIENTSECRET=s", openAPI: true},
		{environ: "OSD_SITE_USERNAME=u OSD_SITE_PASSWORD=p"},
		{environ: "", err: "exactly one login"},
		{environ: "OSD_SITE_APIKEY=k OSD_SITE_USERNAME=u OSD_SITE_PASSWORD=p", err: "exactly one login"},
		{environ: "OSD_SITE_APIKEY=k OSD_SITE_CLIENTID=i", err: "exactly one login"},
		{environ: "OSD_SITE_CLIENTID=i", err: "OSD_SITE_CLIENTSECRET is not set"},
		{environ: "OSD_SITE_CLIENTSECRET=s", err: "OSD_SITE_CLIENTID is not set"},
	} {
		got, err := Load(append(strings.Fields(test.environ), "OSD_SITE_URL=https://192.0.2.2"), fstest.MapFS{})
		if test.err != "" {
			if err == nil || !strings.Contains(err.Error(), test.err) {
				t.Errorf("%q: error %v", test.environ, err)
			}

			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		if got.Site.OpenAPI() != test.openAPI {
			t.Errorf("%q: Open API %t", test.environ, got.Site.OpenAPI())
		}
	}
}

type unreadable struct{ fstest.MapFS }

func (unreadable) ReadFile(string) ([]byte, error) { return nil, fs.ErrPermission }

func TestUnreadableSecretIsAnError(t *testing.T) {
	_, err := Load(required, unreadable{fstest.MapFS{"OSD_SITE_PASSWORD": {}}})
	if err == nil {
		t.Error("no error")
	}
}

func TestInvalidSettings(t *testing.T) {
	for variable, want := range map[string]string{
		"OSD_SITE_URL=":                                               "OSD_SITE_URL",
		"OSD_SITE_USERNAME=":                                          "OSD_SITE_USERNAME",
		"OSD_SITE_PASSWORD=":                                          "OSD_SITE_PASSWORD",
		"OSD_SERVER_TTL=300":                                          "parse",
		"OSD_SERVER_TTL=-1s":                                          "OSD_SERVER_TTL",
		"OSD_SERVER_TTL=1000000h":                                     "OSD_SERVER_TTL",
		"OSD_CRAWLER_HOSTINTERVALL=0s":                                "OSD_CRAWLER_HOSTINTERVALL",
		"OSD_CRAWLER_NETWORKINTERVALL=-1h":                            "OSD_CRAWLER_NETWORKINTERVALL",
		"OSD_SERVER_UDP=false OSD_SERVER_TCP=false":                   "both disabled",
		"OSD_CRAWLER_CONVERTERS_1_REGEX=a":                            "OSD_CRAWLER_CONVERTERS_1_SUBSTITUTE",
		"OSD_CRAWLER_CONVERTERS_1_REGEX=(":                            "OSD_CRAWLER_CONVERTERS_1_REGEX",
		"OSD_CRAWLER_NETWORK_3_NAME=LAN":                              "OSD_CRAWLER_NETWORK_3_DOMAIN",
		"OSD_CRAWLER_NETWORK_3_DOMAIN=a_b":                            "OSD_CRAWLER_NETWORK_3_DOMAIN",
		"OSD_CRAWLER_HOST_1_NAME=a":                                   "OSD_CRAWLER_HOST_1_IP",
		"OSD_CRAWLER_HOST_1_IP=192.0.2.1":                             "OSD_CRAWLER_HOST_1_NAME",
		"OSD_CRAWLER_HOST_1_NAME=a OSD_CRAWLER_HOST_1_IP=2001:db8::1": "OSD_CRAWLER_HOST_1_IP",
		"OSD_CRAWLER_HOST_1_NAME=a OSD_CRAWLER_HOST_1_IP=192.0.2.1 OSD_CRAWLER_HOST_2_NAME=b OSD_CRAWLER_HOST_2_IP=192.0.2.1": "OSD_CRAWLER_HOST_2_IP",
		"OSD_PROMETHEUS_ENABLE=maybe":                     "parse",
		"OSD_LOGGER_URL=http://influx":                    "OSD_LOGGER_TOKEN",
		"OSD_LOGGER_URL=http://influx OSD_LOGGER_TOKEN=t": "OSD_LOGGER_BUCKET",
	} {
		environ := strings.Fields(variable)

		for _, r := range required {
			if name, _, _ := strings.Cut(r, "="); name+"=" != variable {
				environ = append(environ, r)
			}
		}

		_, err := Load(environ, fstest.MapFS{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v", variable, err)
		}
	}
}
