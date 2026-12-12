## orion-cli pki sync

Give every api of the cluster the current api client intermediate

### Synopsis

Give every api of the cluster (orion-cli apis) the current api client intermediate of the cli in
--pki-dir, with the root to check it. An api that has it already keeps what it has; another one
accepts client certificates of it next to the one it has.

pki renew intermediate api-clients does this itself; use this command when an api was unreachable
then. It needs no passphrase: only certificates go to the apis.

```
orion-cli pki sync [flags]
```

### Options

```
  -h, --help[=true|false]   help for sync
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

