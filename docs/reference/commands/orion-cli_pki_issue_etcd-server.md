## orion-cli pki issue etcd-server

Issue the server certificate of an etcd member

### Synopsis

Issue the server certificate of the etcd member NAME, signed by the server intermediate, for
NAME, the names in --san, localhost, 127.0.0.1 and ::1. It can also be used for the connections
between the members (peer TLS).

The files in --out (default: ./NAME):

  server.crt     the certificate and the server intermediate  (--cert-file, --peer-cert-file)
  server.key     its private key                              (--key-file, --peer-key-file)
  client-ca.crt  the etcd client intermediate: etcd only      (--trusted-ca-file, with
                 accepts client certificates signed by it      --client-cert-auth)
  ca.crt         the root, to verify the other members        (--peer-trusted-ca-file)

The names in --advertise-client-urls (and --initial-advertise-peer-urls) of the member must be on
its certificate. The etcd client intermediate is created (signed by the root) when the PKI doesn't
have it yet.

```
orion-cli pki issue etcd-server NAME [flags]
```

### Options

```
      --ca-passphrase-file string      file with the passphrase for the CA keys (- for stdin; default: ORIONCLI_CA_PASSPHRASE, else a prompt)
      --force[=true|false]             overwrite existing files
  -h, --help[=true|false]              help for etcd-server
      --intermediate-validity string   validity of the etcd client intermediate, when it is created (e.g. 3y, 1000d) (default "3y")
      --key-algorithm string           algorithm of the private key (ecdsa-p256, rsa-2048, rsa-3072, rsa-4096) (default "ecdsa-p256")
      --leaf-validity string           validity of the certificate (e.g. 1y, 90d, 2160h) (default "1y")
  -o, --out string                     directory to write the files to (default: ./NAME)
      --san strings                    extra name or ip address of the member (can be repeated)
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

