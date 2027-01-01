## orion-cli pki issue etcd-client

Issue a client certificate for etcd

### Synopsis

Issue a client certificate for etcd with the common name NAME (e.g. orion-keeper), signed by the
etcd client intermediate. Only etcd trusts that intermediate, so the certificate can't be used to log
in to the api, or to PostgreSQL.

The files in --out (default: ./NAME):

  tls.crt  the certificate and the etcd client intermediate  (--store-cert-file)
  tls.key  its private key                                   (--store-key)
  ca.crt   the root, to verify etcd                          (--store-ca-file)

The etcd client intermediate is created (signed by the root) when the PKI doesn't have it yet.

```
orion-cli pki issue etcd-client NAME [flags]
```

### Options

```
      --ca-passphrase-file string      file with the passphrase for the CA keys (- for stdin; default: ORIONCLI_CA_PASSPHRASE, else a prompt)
      --force[=true|false]             overwrite existing files
  -h, --help[=true|false]              help for etcd-client
      --intermediate-validity string   validity of the etcd client intermediate, when it is created (e.g. 3y, 1000d) (default "3y")
      --key-algorithm string           algorithm of the private key (ecdsa-p256, rsa-2048, rsa-3072, rsa-4096) (default "ecdsa-p256")
      --leaf-validity string           validity of the certificate (e.g. 1y, 90d, 2160h) (default "1y")
  -o, --out string                     directory to write the files to (default: ./NAME)
```

### Options inherited from parent commands

```
  -H, --host string        hostname or ip of the api (default "127.0.0.1")
      --pki-dir string     directory with the client certificate of the cli, and the CA (default "~/.orion/cli")
  -p, --port uint16        port of the api (default 8443)
  -T, --timeout duration   timeout for requests to the api (default 30s)
```

### SEE ALSO

* [orion-cli pki issue](orion-cli_pki_issue.md)	 - Issue the certificates of etcd

