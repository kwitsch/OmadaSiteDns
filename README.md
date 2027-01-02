# OmadaSiteDns

[![CI](https://github.com/kwitsch/OmadaSiteDns/actions/workflows/ci.yml/badge.svg)](https://github.com/kwitsch/OmadaSiteDns/actions/workflows/ci.yml)

A DNS server for the devices in a TP-Link Omada site. It reads the active clients, the gateway and the networks from the Omada controller and answers

- `A` queries: `laptop.home` is `192.168.0.10`
- `PTR` queries: `192.168.0.10` is `laptop.home`

Every other name gets `NXDOMAIN`: the service does not forward queries. Use it as the server for your local domains and reverse zones behind another DNS server.

## Quick start

```yaml
services:
  dns:
    image: ghcr.io/kwitsch/omadasitedns
    restart: unless-stopped
    ports:
      - "53:53/udp"
      - "53:53/tcp"
    environment:
      OSD_SITE_URL: https://192.168.0.2
      OSD_SITE_SITE: Home
      OSD_SITE_APIKEY: AK-xxxxxxxx
      OSD_SITE_SKIPVERIFY: "true"
      # replace umlauts
      OSD_CRAWLER_CONVERTERS_1_REGEX: ü
      OSD_CRAWLER_CONVERTERS_1_SUBSTITUTE: ue
      # use the domain "local" for the network "LAN"
      OSD_CRAWLER_NETWORK_1_NAME: LAN
      OSD_CRAWLER_NETWORK_1_DOMAIN: local
```

```bash
docker compose up -d
dig @127.0.0.1 laptop.local
dig @127.0.0.1 -x 192.168.0.10
```

## Image tags

The image is built for `amd64`, `arm64`, `arm/v7` and `arm/v6`.

| Tag           | Content                                                   |
| ------------- | --------------------------------------------------------- |
| `latest`      | most recent release                                       |
| `v<version>`  | release with the git tag of the same name, such as `v0.11` |
| `development` | latest state of the branch `development`                  |

## Configuration

The service is configured with environment variables. Each of them can also be a Docker secret: a file in `/run/secrets` with the name of the variable, which takes precedence. An empty value counts as unset. A value that is missing or invalid stops the service at startup with an error message.

| Variable                                | Default | Description                                                                                  |
| --------------------------------------- | ------- | -------------------------------------------------------------------------------------------- |
| `OSD_SITE_URL`                          |         | **required**, address of the controller, such as `https://192.168.0.2`                       |
| `OSD_SITE_APIKEY`                       |         | API key of the Open API, see [below](#login)                                                 |
| `OSD_SITE_CLIENTID`                     |         | client ID of the Open API                                                                    |
| `OSD_SITE_CLIENTSECRET`                 |         | client secret, required with a client ID                                                     |
| `OSD_SITE_USERNAME`                     |         | user name for the web API                                                                    |
| `OSD_SITE_PASSWORD`                     |         | password, required with a user name                                                          |
| `OSD_SITE_SITE`                         |         | name of the site as shown in the web interface; empty for the default site                   |
| `OSD_SITE_SKIPVERIFY`                   | `false` | accept any TLS certificate of the controller, see [below](#tls-certificate-of-the-controller) |
| `OSD_SERVER_UDP`                        | `true`  | answer over UDP                                                                              |
| `OSD_SERVER_TCP`                        | `true`  | answer over TCP; one of the two has to be enabled                                            |
| `OSD_SERVER_TTL`                        | `5m`    | how long clients may keep an answer                                                          |
| `OSD_CRAWLER_HOSTINTERVALL`             | `5m`    | time between two reads of clients and gateway                                                |
| `OSD_CRAWLER_NETWORKINTERVALL`          | `60m`   | time between two reads of the networks                                                       |
| `OSD_CRAWLER_CONVERTERS_<n>_REGEX`      |         | [regular expression](https://pkg.go.dev/regexp/syntax) to replace in client names            |
| `OSD_CRAWLER_CONVERTERS_<n>_SUBSTITUTE` |         | replacement; it can use groups such as `$1` and needs at least one of `a-z`, `0-9` and `-`   |
| `OSD_CRAWLER_NETWORK_<n>_NAME`          |         | name of a network that gets another domain, in upper or lower case                           |
| `OSD_CRAWLER_NETWORK_<n>_DOMAIN`        |         | domain of that network                                                                       |
| `OSD_CRAWLER_HOST_<n>_NAME`             |         | name of a host with a fixed address, see [below](#fixed-addresses)                           |
| `OSD_CRAWLER_HOST_<n>_IP`               |         | IPv4 address of that host                                                                    |
| `OSD_LOGGER_URL`                        |         | InfluxDB 2 server for the query log; without it queries are not logged                       |
| `OSD_LOGGER_TOKEN`                      |         | access token, required with a URL                                                            |
| `OSD_LOGGER_ORG`                        |         | organization, required with a URL                                                            |
| `OSD_LOGGER_BUCKET`                     |         | bucket, required with a URL                                                                  |
| `OSD_PROMETHEUS_ENABLE`                 | `false` | serve metrics for Prometheus on port 4000, see [below](#metrics)                             |
| `OSD_VERBOSE`                           | `0`     | `1` logs every host and query, `2` also every response of the controller with its tokens     |

`<n>` is any number that is unique within its group. Durations need a unit, for example `90s` or `12h`.

The service always listens on port 53, and on port 4000 if the metrics are enabled. Use the port mapping of Docker for other ports. The container runs as the unprivileged user `1001`, which can open port 53 with the default network settings of Docker, but not with `network_mode: host`.

## Health check

The image has a Docker healthcheck that runs `/omadasitedns healthcheck`. It reads the configuration and asks `127.0.0.1:53` over every enabled protocol. The container is healthy when all of them answer; an invalid configuration or an unanswered query makes the check fail with a non-zero exit code.

## Login

Exactly one of these logins is needed:

| Login                                           | API                                                                       | Controller                      |
| ----------------------------------------------- | ------------------------------------------------------------------------- | ------------------------------- |
| `OSD_SITE_APIKEY`                               | [Omada Open API](https://omada-northbound-docs.tplinkcloud.com/)          | 6.4 or later                    |
| `OSD_SITE_CLIENTID` and `OSD_SITE_CLIENTSECRET` | Omada Open API                                                            | earlier, if it has the Open API |
| `OSD_SITE_USERNAME` and `OSD_SITE_PASSWORD`     | API of the web interface, which TP-Link does not document                 | without the Open API            |

Create the credential for the Open API in the controller at **Settings > Platform Integration > Open API**, in the mode **API Key** or **Client**, with the permission to view the clients, devices and network configuration of the site. `OSD_SITE_URL` is its **Interface Access Address**. Use a separate credential or user for each application and site.

With the Open API, a controller before 6.2 does not tell which site is the default one: set `OSD_SITE_SITE` if it has more than one.

## Host names

A host name is the converted name of the client, followed by the domain of its network. A network has the domain that is set in the controller or with `OSD_CRAWLER_NETWORK_<n>_DOMAIN`.

1. The name is converted to lower case.
2. The converters are applied in the order of their numbers.
3. All characters except `a-z`, `0-9` and `-` are removed.

A client is skipped if a part of the result between the dots is empty, starts or ends with `-` or has more than 63 characters, or if the result has more than 253 characters in total. A client without an address in one of the networks is skipped as well. The gateway is served with its address in every network.

A host that disconnects keeps its last address until another host gets that address or the service restarts. When the controller cannot be reached, the service keeps answering with the known hosts and tries again at the next interval. Only at startup such a failure stops it.

### Fixed addresses

The controller reports only one address for each client. For a device with more than one, for example a member of a cluster with a floating address, it can be any of them, and it can change with every read. Configure the addresses of such devices:

```yaml
OSD_CRAWLER_HOST_1_NAME: DNS Node 1
OSD_CRAWLER_HOST_1_IP: 192.168.0.51
OSD_CRAWLER_HOST_2_NAME: DNS Node 2
OSD_CRAWLER_HOST_2_IP: 192.168.0.52
# the floating address gets its own name
OSD_CRAWLER_HOST_3_NAME: DNS
OSD_CRAWLER_HOST_3_IP: 192.168.0.53
```

The name is converted like the name of a client, and the address has to be in one of the networks. What the controller reports for the same host name or the same address is ignored. A fixed host is served even if the device is not connected.

## TLS certificate of the controller

A controller usually has a self-signed certificate and then needs `OSD_SITE_SKIPVERIFY=true`. The connection is encrypted in that case, but another device in the network can pretend to be the controller and read the password or credential. For a private certificate authority, mount a directory with its certificate and set `SSL_CERT_DIR` to that directory instead.

## Query log

Each query is a point in InfluxDB. The measurement is the value of `HOSTNAME`, which Docker sets to the container ID unless `hostname` is configured. The fields are `ClientIP`, `ClientName`, `QuestionType`, `QuestionName`, `EffectiveTLDP`, `Answer`, `ResponseCode`, `ResponseType`, `Reason`, `DurationMs` and `Application`. Entries are dropped when the database is too slow; answers are never delayed.

## Metrics

With `OSD_PROMETHEUS_ENABLE=true` the service serves metrics for Prometheus over HTTP at `/metrics` on port 4000. Without it the port stays closed. The port is fixed in the container; map it to use another one:

```yaml
ports:
  - "9100:4000"
```

| Metric                                              | Type    | Description                                                                 |
| --------------------------------------------------- | ------- | --------------------------------------------------------------------------- |
| `omadasitedns_cache_entries{type="A"}`              | gauge   | known names                                                                 |
| `omadasitedns_cache_entries{type="PTR"}`            | gauge   | known addresses                                                             |
| `omadasitedns_queries_total{result="hit"}`          | counter | queries since the start for a known name or address                         |
| `omadasitedns_queries_total{result="miss"}`         | counter | queries since the start for an unknown one, answered with `NXDOMAIN`        |
| `omadasitedns_queries_last_hour{result="hit"}`      | gauge   | queries of the last 60 minutes for a known name or address                  |
| `omadasitedns_queries_last_hour{result="miss"}`     | gauge   | queries of the last 60 minutes for an unknown one, answered with `NXDOMAIN` |
| `omadasitedns_queries_last_24_hours{result="hit"}`  | gauge   | queries of the last 24 hours for a known name or address                    |
| `omadasitedns_queries_last_24_hours{result="miss"}` | gauge   | queries of the last 24 hours for an unknown one, answered with `NXDOMAIN`   |

A query for a known name with another record type, such as `AAAA`, has an empty answer and is a hit. All query values start at 0 when the service starts. Use the counter with `rate()` and `increase()`. The values for the last hour and the last 24 hours are sliding windows that move every minute; they can go down, so use them directly. The endpoint has no login: publish the port only where the metrics may be read.

## Development

Requires the Go version from `go.mod`.

```bash
go test ./...
golangci-lint run
docker build -t omadasitedns .
.github/scripts/smoke-test.sh omadasitedns
```

[AGENTS.md](AGENTS.md) describes the structure and the rules of the repository.

## License

[The Unlicense](LICENSE)
