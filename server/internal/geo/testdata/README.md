# GeoIP test databases

`GeoLite2-ASN-Test.mmdb` and `GeoLite2-City-Test.mmdb` are MaxMind's test
databases, copied unchanged from the `test-data/` directory of
[maxmind/MaxMind-DB](https://github.com/maxmind/MaxMind-DB/tree/1b0113ab55f0428c00fe30b9709742ac52f4e9cc/test-data)
(the files as of commit `1b0113ab55f0428c00fe30b9709742ac52f4e9cc`).

They hold a small set of sample records made for testing readers, not the real
GeoLite2 data, so they are small enough to commit. The geo package tests
and the local smoke test (`deploy/docker-compose.smoke.yml`) use them in place
of the real databases.

SHA-256:

```
a0f9e8614ad582ba1af3eeb18ead666f73ad6e4cbd5280f80d5d4d95bbe6c3f1  GeoLite2-ASN-Test.mmdb
8b6b4983c0d6c61d293f6da4a01f037c22b7c4457621e64289220dc86cd2506f  GeoLite2-City-Test.mmdb
```

## Licence

Copyright (c) 2013 - 2026 by MaxMind, Inc. Licensed under the
[Apache License, Version 2.0](https://github.com/maxmind/MaxMind-DB/blob/main/LICENSE-APACHE)
or the [MIT License](https://github.com/maxmind/MaxMind-DB/blob/main/LICENSE-MIT),
at your option.
