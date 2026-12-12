## orion-cli pki sign

Sign the pending certificate requests of the keepers

### Synopsis

Sign the pending certificate requests of the keepers, for the server certificates of PostgreSQL.

Every keeper makes its own private key, which never leaves its host, and puts a certificate request
in the store: when it has no certificate yet, when a name it needs is missing from its certificate,
or when its certificate nears its expiry. This command gets the pending requests through the api,
signs them with the postgres intermediate, and gives the certificates back to the api, which stores
them for the keepers.

The postgres intermediate is created (signed by the root) when the PKI doesn't have it yet. It only
signs certificates of PostgreSQL, so a certificate of a keeper can never pass as the api.

The certificates get the names in the requests. Check them with --dry-run first: it lists the
pending requests without signing them. To sign without anyone at a terminal, e.g. from a timer on
the host with the CA keys, give the passphrase with --ca-passphrase-file or ORIONCLI_CA_PASSPHRASE.

```
orion-cli pki sign [flags]
```

### Options

```
      --ca-passphrase-file string      file with the passphrase for the CA keys (- for stdin; default: ORIONCLI_CA_PASSPHRASE, else a prompt)
      --dry-run[=true|false]           list the pending requests, without signing them
  -h, --help[=true|false]              help for sign
      --intermediate-validity string   validity of the postgres intermediate, when it is created (e.g. 3y, 1000d) (default "3y")
      --leaf-validity string           validity of the certificates (e.g. 1y, 90d, 2160h) (default "1y")
```

### Options inherited from parent commands

```
  -H, --host string        hostname or ip of the api (default "127.0.0.1")
      --pki-dir string     directory with the client certificate of the cli, and the CA (default "~/.orion/cli")
  -p, --port uint16        port of the api (default 8443)
  -T, --timeout duration   timeout for requests to the api (default 30s)
```

### SEE ALSO

* [orion-cli pki](orion-cli_pki.md)	 - Manage the certificates of Orion

