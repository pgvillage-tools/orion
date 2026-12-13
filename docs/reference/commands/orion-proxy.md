## orion-proxy



```
orion-proxy [flags]
```

### Options

```
      --advertise-address strings            addresses clients connect to the proxy with (comma separated, e.g. a host name and a vip): the keepers add them to the certificate of PostgreSQL. Default: the listen address, or the host name when the proxy listens on all addresses
      --cluster-name string                  cluster name
  -h, --help[=true|false]                    help for orion-proxy
      --listen-address string                proxy listening address (default "127.0.0.1")
      --log-color[=true|false]               enable color in log output (default if attached to a terminal)
      --log-components string                log levels per component, over --log-level, e.g. keeper=debug,kv-store=warn (a component without a level is at debug); components: keeper, kv-store, orion-cli, postgres, postgres-utils, proxy, sentinel, web-api
      --log-level string                     debug, info (default), warn or error (default "info")
      --metrics-listen-address string        metrics listen address i.e "0.0.0.0:8080" (disabled by default)
      --port string                          proxy listening port (default "5432")
      --stop-listening[=true|false]          stop listening on store error (default true)
      --store-backend string                 store backend type: etcdv3, or kubernetes (k8s) (default "etcdv3")
      --store-ca-file string                 verify certificates of HTTPS-enabled store servers using this CA bundle
      --store-cert-file string               certificate file for client identification to the store
      --store-endpoints string               a comma-delimited list of store endpoints (use https for tls) (default: http://127.0.0.1:2379)
      --store-key string                     private key file for client identification to the store
      --store-prefix string                  the store base prefix (default "orion/cluster")
      --store-skip-tls-verify[=true|false]   skip store certificate verification (insecure!!!)
      --store-timeout duration               store request timeout (default 5s)
      --tcp-keepalive-count int              set tcp keepalive probe count number
      --tcp-keepalive-idle int               set tcp keepalive idle (seconds)
      --tcp-keepalive-interval int           set tcp keepalive interval (seconds)
```

