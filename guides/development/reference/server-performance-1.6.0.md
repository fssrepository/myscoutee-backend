# Server performance for MyScoutee 1.6.0

On five public reads, the Go and Rust monoliths served 11.9 and 12.7 times
as many requests per second as Java 1.5.2. Rust had the highest backend
throughput, 6.4% above Go. Go used the least memory in both products.

Help had the highest p95 latency on the Java backend. On both native
backends, the demo profile selector took the longest at p95. On Template the two
native servers were effectively tied. Both served 44% more requests
per second than Java 1.5.2. The two Java versions' throughput ranges
overlapped in both products.

The [KVM results](#kvm-microservices) cover all eight Backend services and
four Template services. The same five requests used eight clients on KVM
and sixteen on the monolith. The comparisons below are within each deployment.

## Monolith public reads

| Product | Server | Req/s | Mean ms | p50 ms | p95 ms | p99 ms | RSS MiB | Peak MiB | Peak cores |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Backend | Java 1.5.2 | 143 | 107.53 | 38.55 | 436.83 | 563.40 | 1619.1 | 1873.8 | 8.85 |
| Backend | Java 1.6.0 | 151 | 102.37 | 33.00 | 420.01 | 546.41 | 1722.6 | 2109.8 | 9.74 |
| Backend | Go 1.6.0 | 1,708 | 7.99 | 4.33 | 25.00 | 30.87 | 63.5 | 69.2 | 2.83 |
| Backend | Rust 1.6.0 | 1,817 | 7.48 | 4.09 | 23.22 | 28.32 | 127.9 | 128.0 | 2.04 |
| Template | Java 1.5.2 | 2,340 | 5.45 | 4.72 | 9.77 | 15.32 | 700.0 | 736.1 | 6.06 |
| Template | Java 1.6.0 | 2,289 | 5.57 | 4.79 | 10.03 | 15.42 | 696.5 | 746.4 | 6.02 |
| Template | Go 1.6.0 | 3,380 | 3.59 | 2.83 | 7.42 | 12.59 | 27.3 | 28.4 | 2.08 |
| Template | Rust 1.6.0 | 3,381 | 3.60 | 2.80 | 7.74 | 12.79 | 35.2 | 35.4 | 1.40 |

Each row uses three trials. The table shows the median of each trial statistic,
including the trial median RSS. The two peak columns use the highest sampled
value across all three trials. The 549,350 timed requests returned HTTP 200.
The five JSON responses matched the Java 1.5.2 control within each product
before the timed runs.

### Latency by endpoint

Each value is the median of the three per-endpoint p95 latencies in milliseconds.

| Product | Server | Help | Privacy | Terms | Eligibility | Demo selector |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Backend | Java 1.5.2 | 563.40 | 55.59 | 55.29 | 58.13 | 152.33 |
| Backend | Java 1.6.0 | 546.41 | 50.24 | 56.45 | 55.34 | 147.13 |
| Backend | Go 1.6.0 | 8.31 | 7.33 | 6.98 | 7.83 | 30.84 |
| Backend | Rust 1.6.0 | 6.90 | 6.81 | 6.35 | 7.25 | 28.32 |
| Template | Java 1.5.2 | 7.13 | 7.22 | 6.98 | 7.05 | 12.23 |
| Template | Java 1.6.0 | 7.68 | 7.68 | 8.04 | 7.65 | 12.74 |
| Template | Go 1.6.0 | 4.65 | 4.54 | 4.50 | 5.55 | 10.29 |
| Template | Rust 1.6.0 | 4.58 | 4.45 | 4.38 | 5.72 | 10.93 |

### Why the backend and template differ

Every client repeated the same five GET requests in the order below. The
table gives response body sizes in bytes from the Java 1.5.2 controls.
Java 1.6.0 and Rust returned the same sizes. Go added one trailing newline
per response. The two products have different fixtures.

| Path | Backend | Template |
| --- | ---: | ---: |
| `/help/active?lang=en` | 30,935 | 1,625 |
| `/privacy/active?lang=hu` | 12,959 | 2,353 |
| `/terms/active?lang=en` | 6,997 | 2,009 |
| `/auth/eligibility?latitude=47.50&longitude=19.03` | 112 | 112 |
| `/auth/demo-users?limit=8` | 3,288 | 793 |
| Total per cycle | 54,291 | 6,892 |

The Java backend's help p95 was 563.40 ms on 1.5.2, compared with 7.13 ms
on Template. In both Java versions, `HelpCenterService.activeState` loads
all revisions in the requested group for help, then selects the active
English revision in Java. With no group specified, 1,210 revisions in the
[backend fixture](../../../server/docker/conf/mongodb/e2e_db/helpCenterRevisions.json)
and 38 in Template match the group filter. Go and Rust also filter by
document type, language and active flag in MongoDB, sort by descending
version and request one result. These differences likely contribute to the
gap. The timings include all request handling and do not isolate database
time. The ratios above apply to this request mix, including the query
differences.

### Monolith scope and method

- One Ubuntu 22.04 host with an Intel Core i5-1335U, 12 logical CPUs and
  15.3 GiB RAM ran Docker 29.10.1 and the Node.js 24.22.1 client. Each stack
  ran alone with fresh product fixtures, the same supporting images and no
  Docker CPU or memory quota. Go reported GOMAXPROCS 12 and Tokio 12 workers.
  Both backend JVMs used `-Xms512m -Xmx2g`. Both template JVMs used default
  heap sizing.
- The [public read scenario](../../../tests/e2e/stress/backend/scenarios/server-public-reads.json)
  used 16 concurrent clients. Each cycled through help, privacy, terms,
  country eligibility and the demo profile selector. Requests went directly
  to port 8080 through a loopback port mapping. Client work and the database
  shared the host with the server. These results cover this workload only.
  They exclude browser startup, nginx, TLS, writes and the KVM services.
- Each stack warmed up for 15 seconds before three 12-second trials.
  The runner measured HTTP latency and throughput. A host sampler read
  `VmRSS` and CPU time from the server process under `/proc` every 250 ms
  while each trial ran. RSS includes resident JVM or native runtime memory.
  Peak cores is the largest interval CPU time divided by elapsed time.
- The baseline used the original Java 1.5.2 images. The backend and template
  server source revisions were `af7cc3b` and `8bd7cb8`. The 1.6.0 Git tree IDs
  were `0076ed9ee68f` for the backend server, `7ec1877e2cec` for the
  template server and `8272c82ff08d` for Base.

### Monolith trial details

| Product | Server | Local image ID | Trial 1 req/s | Trial 2 req/s | Trial 3 req/s | Requests |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| Backend | Java 1.5.2 | `640380cb5760` | 143 | 141 | 183 | 5,765 |
| Backend | Java 1.6.0 | `9bdb0fd2dc32` | 140 | 151 | 181 | 5,780 |
| Backend | Go 1.6.0 | `be15af3c9feb` | 1,676 | 1,708 | 1,770 | 62,055 |
| Backend | Rust 1.6.0 | `3ede25b726b8` | 1,768 | 1,840 | 1,817 | 65,290 |
| Template | Java 1.5.2 | `904f27412e5f` | 2,227 | 2,354 | 2,340 | 83,250 |
| Template | Java 1.6.0 | `b450bd632abf` | 2,241 | 2,386 | 2,289 | 83,150 |
| Template | Go 1.6.0 | `5c5b9f0cf3d4` | 3,434 | 3,378 | 3,380 | 122,455 |
| Template | Rust 1.6.0 | `83e48dcef4a8` | 3,359 | 3,382 | 3,381 | 121,605 |

### Running the same client

Use a fresh, isolated E2E stack with its own seeded database. Set
`E2E_STRESS_BASE_URL` to the server's HTTP loopback address without an
`/api` prefix. Run the backend repository's client for both products.

```sh
export E2E_STRESS_MODE=contract E2E_SKIP_E2E_RESET=true
client=tests/e2e/stress/backend/run.mjs
node "$client" --scenario server-public-reads --users 16 --duration-ms 15000
for trial in 1 2 3; do
  node "$client" --scenario server-public-reads --users 16 --duration-ms 12000 --record
done
```

## KVM microservices

The KVM comparison used the same five requests in the same order as the
monolith. Each product used Java 1.6.0 as its control. The JSON from
each of the five checks matched across languages within that product.
All 70,265 timed requests returned HTTP 200.

| Product | Server | Req/s | Mean ms | p50 ms | p95 ms | p99 ms | RSS MiB | Peak MiB | Peak cores |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Backend | Java 1.6.0 | 52 | 150.65 | 40.64 | 672.17 | 911.80 | 2896.1 | 2951.0 | 3.28 |
| Backend | Go 1.6.0 | 767 | 9.28 | 4.62 | 33.45 | 45.88 | 697.9 | 707.1 | 1.27 |
| Backend | Rust 1.6.0 | 798 | 8.86 | 4.49 | 31.49 | 42.00 | 519.8 | 522.1 | 1.12 |
| Template | Java 1.6.0 | 101 | 77.00 | 15.31 | 383.80 | 472.15 | 1130.3 | 1153.7 | 2.15 |
| Template | Go 1.6.0 | 115 | 67.41 | 8.74 | 346.02 | 410.23 | 88.9 | 89.2 | 0.24 |
| Template | Rust 1.6.0 | 111 | 70.33 | 8.55 | 364.01 | 441.36 | 87.1 | 87.1 | 0.16 |

Each run used a single KVM guest with four virtual CPUs. The backend had
8 GiB of RAM and eight application services. Template had 6 GiB and four
application services. The same service limits applied across languages.
The CPU limit was two cores per service. Identity and community each had
a 1,024 MiB memory limit and help had 512 MiB. The other services each
had 768 MiB. Each language used the same guest and persistent data for
that product. The demo selector response was 3,577 bytes on Backend and
788 bytes on Template under Java, compared with 3,288 and 793 bytes on
the isolated monolith fixtures. Each rollout passed its public and session
checks. Application containers were ready before and after each series
with unchanged container IDs and zero restarts.

Memory is the sum of the application processes' resident set sizes sampled
every 250 ms inside the guest. Shared memory can count more than once.
The CPU column uses the highest sampled sum of process CPU time divided
by elapsed time. These numbers exclude the database, gateway, other
supporting services and the VM itself.

The functional checks went through the normal gateway. Its request policy
allows 30 requests per second per client, with a burst of 120. An initial
Java warmup hit HTTP 429 and was discarded. The policy stayed enabled.
For the timed runs the same host client used a single SSH connection and
two loopback forwards to the Kubernetes services' application ports.
The help service handled the three document requests and contacted
identity for authorization. The identity service handled the other two.
This measures application throughput with SSH and inter-service calls.

Use the same scenario with absolute URLs to the two forwards, eight
clients, a 15 second warmup and three 12 second trials. Eight clients
fit the limit on concurrent remote calls. Compare rows within a product
and deployment. The monolith used 16 clients and a direct connection on
the host.

The native runs used Base tree `7d87e7e76922`, server trees `0ae8fc343a20`
and `7ec1877e2cec` for Backend and Template, and microservices tree
`087e2824c986`. These measurements precede the final notification and
account cleanup wiring. Neither operation was part of the five public reads.

### KVM p95 latency by endpoint in milliseconds

| Product | Server | Help | Privacy | Terms | Eligibility | Demo selector |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Backend | Java 1.6.0 | 911.80 | 190.05 | 167.04 | 21.06 | 89.36 |
| Backend | Go 1.6.0 | 8.85 | 8.73 | 8.14 | 9.33 | 45.88 |
| Backend | Rust 1.6.0 | 8.10 | 7.79 | 7.66 | 8.18 | 42.00 |
| Template | Java 1.6.0 | 25.32 | 23.25 | 24.94 | 46.03 | 472.15 |
| Template | Go 1.6.0 | 20.60 | 21.75 | 19.54 | 46.87 | 410.23 |
| Template | Rust 1.6.0 | 20.75 | 21.41 | 22.96 | 47.70 | 441.36 |

### KVM trials

| Product | Server | Trial 1 req/s | Trial 2 req/s | Trial 3 req/s | Requests |
| --- | --- | ---: | ---: | ---: | ---: |
| Backend | Java 1.6.0 | 50 | 52 | 52 | 1,950 |
| Backend | Go 1.6.0 | 785 | 767 | 751 | 27,715 |
| Backend | Rust 1.6.0 | 760 | 824 | 798 | 28,655 |
| Template | Java 1.6.0 | 101 | 102 | 91 | 3,600 |
| Template | Go 1.6.0 | 120 | 115 | 114 | 4,275 |
| Template | Rust 1.6.0 | 111 | 111 | 112 | 4,070 |

### KVM memory by service

These are medians of the three per-service median RSS values in MiB.
The overall figures above use simultaneous samples, so adding the
individual medians may give a different result.

| Product | Service | Java | Go | Rust |
| --- | --- | ---: | ---: | ---: |
| Backend | affinity | 386.9 | 125.8 | 74.4 |
| Backend | assets | 280.2 | 23.1 | 25.0 |
| Backend | communication | 468.6 | 131.1 | 80.6 |
| Backend | community | 391.8 | 121.1 | 82.7 |
| Backend | help | 444.5 | 20.2 | 16.1 |
| Backend | identity | 408.5 | 70.1 | 90.5 |
| Backend | network | 253.0 | 107.9 | 73.7 |
| Backend | payments | 262.9 | 98.7 | 76.8 |
| Template | communication | 290.6 | 24.9 | 24.2 |
| Template | help | 262.9 | 19.4 | 15.6 |
| Template | identity | 334.3 | 25.0 | 27.8 |
| Template | media | 242.5 | 19.6 | 19.5 |
