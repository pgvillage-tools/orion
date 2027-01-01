## orion-cli pki issue

Issue the certificates of etcd

### Synopsis

Issue the server certificates of the etcd members and the client certificates of the components
for etcd, as files.

The components need their etcd client certificate before they can reach the store, so these
certificates can't go through the store like those of PostgreSQL: the cli makes the private key and
the certificate, and writes them to --out. Copy them to the host that needs them.

The cli keeps a copy of every certificate it issued in the issued directory of --pki-dir, so
`orion-cli pki list` shows them and when they expire.

### Options

```
  -h, --help[=true|false]   help for issue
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
* [orion-cli pki issue etcd-client](orion-cli_pki_issue_etcd-client.md)	 - Issue a client certificate for etcd
* [orion-cli pki issue etcd-server](orion-cli_pki_issue_etcd-server.md)	 - Issue the server certificate of an etcd member

