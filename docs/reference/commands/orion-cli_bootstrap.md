## orion-cli bootstrap

Bootstrap an api that started without certificates

### Synopsis

Bootstrap an api that started without certificates (bootstrap mode).

The cli checks on the probe port (--probe-port) that the api is in bootstrap mode, and connects to
the api port (--host, --port). The api has a temporary self-signed certificate, which the cli can't
verify: instead, the api and the cli prove to each other that they know the bootstrap secret,
without sending it.

The bootstrap secret is the one the api logged at its start, or the one it was given. It is read from
--bootstrap-secret-file, else from ORIONCLI_BOOTSTRAP_SECRET, else the cli asks for it on the terminal.

On the first bootstrap, the cli creates its bootstrap key pair in --pki-dir (bootstrap.key and
bootstrap.pub): the api encrypts the CA keys and the private key of the cli certificate to it. The
private key is encrypted with the passphrase of the CA keys (--ca-passphrase-file, else
ORIONCLI_CA_PASSPHRASE, else a prompt).

Then the api creates the root, the intermediates, its own certificate (with the names in --api-san
too) and the client certificate of the cli, with the subject of --org, --country, --state and
--locality (like pki init), and hands them over. The cli checks them, and stores them
in --pki-dir like `orion-cli pki init` does, with the CA keys encrypted with the passphrase. It
doesn't overwrite existing files. The api then switches to normal mode, and the cli confirms with its
new client certificate, after which the api deletes the archive with the CA keys.

With --join, the api joins the PKI of an api that was bootstrapped before (several apis for one
cluster): it doesn't make a CA. After the proofs, the api makes its key and sends a certificate
request with the names it detects (and --api-san); the cli signs it with the server intermediate
(it needs the CA keys in --pki-dir and their passphrase), and sends the certificate with the root
and the api client intermediate. The api checks that the root is the one of the PKI of the cluster
(claimed in the store by the first api), stores them and switches to normal mode, and the cli
confirms with its client certificate. No CA key leaves the cli.

```
orion-cli bootstrap [flags]
```

### Options

```
      --api-san strings                extra name or address for the api certificate, on top of the ones the api detects (repeatable)
      --bootstrap-secret-file string   file with the bootstrap secret (- for stdin; default: ORIONCLI_BOOTSTRAP_SECRET, else a prompt)
      --ca-passphrase-file string      file with the passphrase for the CA keys and the bootstrap key (- for stdin; default: ORIONCLI_CA_PASSPHRASE, else a prompt)
      --country string                 two letter country code (C) in the subject of the certificates, e.g. NL
  -h, --help[=true|false]              help for bootstrap
      --join[=true|false]              join the PKI of an api that was bootstrapped before, with the CA keys in --pki-dir, instead of creating one
      --locality string                locality or city (L) in the subject of the certificates
      --org string                     organisation (O) in the subject of the certificates (default "PGVillage")
      --probe-port uint16              probe port of the api (default 8080)
      --state string                   state or province (ST) in the subject of the certificates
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
* [orion-cli bootstrap confirm](orion-cli_bootstrap_confirm.md)	 - Confirm a bootstrap with the client certificate of the cli

