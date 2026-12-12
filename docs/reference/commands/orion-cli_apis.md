## orion-cli apis

List the apis of the cluster

### Synopsis

List the apis of the cluster: every api in normal mode publishes in the store where clients reach
it (its --advertise-address), the serial and the expiry of the certificate it serves with, and the
api client intermediates it accepts client certificates of. An api that stops drops out of the list
within 30 seconds.

```
orion-cli apis [flags]
```

### Options

```
  -f, --format string       output format: json, or text (the default)
  -h, --help[=true|false]   help for apis
```

### Options inherited from parent commands

```
  -H, --host string        hostname or ip of the api (default "127.0.0.1")
      --pki-dir string     directory with the client certificate of the cli, and the CA (default "~/.orion/cli")
  -p, --port uint16        port of the api (default 8443)
  -T, --timeout duration   timeout for requests to the api (default 30s)
```

### SEE ALSO

* [orion-cli](orion-cli.md)	 - orion command line interface

