## orion-cli probe

Show the mode and health of the api, from its probe port

### Synopsis

Show the mode and health of the api on --host, from its probe port (--probe-port, plain HTTP,
no authentication): whether it is live (/livez), ready (/readyz: not starting or stopping, and its
store answers), and its mode (/status): bootstrap (waiting for orion-cli bootstrap) or normal.

It needs no certificates, so it also works before the bootstrap. It exits with an error when the api
isn't ready; with --wait, it waits up to that long for it first, e.g. in a script that starts the api
and then bootstraps it.

```
orion-cli probe [flags]
```

### Options

```
  -f, --format string       output format: json, or text (the default)
  -h, --help[=true|false]   help for probe
      --probe-port uint16   probe port of the api (default 8080)
      --wait duration       wait up to this long for the api to be ready (e.g. 1m)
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

