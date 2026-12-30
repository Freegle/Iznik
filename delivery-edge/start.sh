#!/bin/sh
# dnsmasq goes into the background once it is listening. If it ever stops, lookups fail and the
# proxy serves only what it has cached: it never falls back to unfiltered DNS.
set -e
dnsmasq
exec nginx -g 'daemon off;'
