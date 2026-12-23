# MyScoutee Backend

**The platform behind meetings, not swipes.**

MyScoutee Backend supports Dating, Work and Community experiences: mutual
priorities, group and event coordination, work campaigns, service offerings,
community cases, announcements and voting. Ratings remain human decisions;
API/MCP exposes the permitted organizing operations and scoped queries.

Its goal is a **completed, mutually welcomed real-world meeting**.

## Building a 1.6.0 server

Run `git submodule update --init --recursive` to populate `server/app`
and the frontend. The server submodule pins `myscoutee-server`.
Keep private runtime files in `server/secrets`.

Select `go` (the default), `java` or `rust` with `SERVER_LANGUAGE` in
`server/.env` or the shell before building. Java resolves the versioned Base
libraries from Maven. Go and Rust builds need the matching
[`myscoutee-base`](https://github.com/fssrepository/myscoutee-base)
checkout alongside this repository. Compose passes the selected language's
directory to Docker as a build context.

```sh
export MYSCOUTEE_VERSION=1.6.0
docker compose -f server/docker-compose.e2e.yml build server
```

The default build creates only `myscoutee-server:1.6.0-go-e2e`. Each image runs its own
executable. To change languages, build or pull the selected image and
recreate the `server` service.

For local development, install the locked dependencies in `config/packaging`
before the first dev build, or set `MYSCOUTEE_PACKAGING_SOURCE` to the absolute
path of a matching `myscoutee-packaging` checkout. The `mongodb-sync` image
uses its migration runner with this project's migrations. It upgrades retained
demo databases after the initial seed import and before the API starts.

Start the development stack with
`docker compose -f server/docker-compose-dev.yml up -d --build`.
Stop the active stack before starting another profile or running an independent
frontend build.

When reusing a Java checkout from 1.5.2, run
`(cd server/app/java && ./gradlew clean)` once before the local build.
The ownership check rejects stale classes moved to Base. For unpublished
Base builds, set `MYSCOUTEE_BASE_REPOSITORY` to the local Maven repository
URI for Gradle. The Java E2E Docker build uses GitHub Packages.

The 1.6.0 Debian package and server image include the selected language.
The other Compose services share image tags across languages. For the
[KVM lab](https://github.com/fssrepository/myscoutee-microservices#rebuild-a-deployment),
export `SERVER_LANGUAGE` in the shell before building and deploying the
eight service images. Each language has a separate image lock.
The [server benchmarks](guides/development/reference/server-performance-1.6.0.md)
compare throughput, latency and memory use in both products against Java 1.5.2.

Keep server messages in `server/docker/conf/mongodb/server-i18n.json`.
The Mongo importer loads them alongside each generated UI catalog into
`i18n_messages`. Use a unique key per language across both inputs.
The frontend seed generator owns the per-database JSON files.

For local production checks without an Admin SDK credential, set
`FIREBASE_ENABLED=false`. When enabled, Firebase requires a valid service
account in `server/secrets/firebase-service-account.json`.

For a partial update of the 1.5.0 Debian installation, use the signed 1.5.2
client tools. Select `server` followed by `nginx`. The client preserves the
installed Compose service name and rollback state. Production nginx resolves
the API by its stable container name. A full install uses the new service name.

## Downloads

[1.5.2 Java server and web update](guides/development/releases/v1.5.2.md)

[1.5.1 partial update and mobile setup](guides/development/releases/v1.5.1.md)

### Installer

[Download the signed 1.5.0 Debian installer](https://github.com/fssrepository/myscoutee-backend/releases/tag/v1.5.0).
It includes the client tools under `/usr/share/myscoutee/`. For installations
using the former repository, set
`MYSCOUTEE_UPDATE_GITHUB_REPOSITORY=fssrepository/myscoutee-backend`.

See the [installation guide](guides/development/reference/packaging.md)
and [release record](guides/development/releases/v1.5.0.md).

### Documentation PDFs

| Document | Document version | Applies to | PDF |
|---|---:|---:|---|
| Operations Manual | 1.4.1 | MyScoutee 1.4.1 | [PDF](guides/publication/manuals/MyScoutee_Operations_Manual_EN.pdf) |
| Administrator Manual | 1.4.1 | MyScoutee 1.4.1 | [PDF](guides/publication/manuals/MyScoutee_Administrator_Manual_EN.pdf) |
| User Manual | 1.4.1 | MyScoutee 1.4.1 | [PDF](guides/publication/manuals/MyScoutee_User_Manual_EN.pdf) |
| Integration API Guide | 1.4.1 | MyScoutee 1.4.1 / client 1.6.0 | [PDF](guides/publication/manuals/MyScoutee_Integration_API_Guide_EN.pdf) |
| MCP User Guide | 1.4.1 | MyScoutee 1.4.1 / client 1.6.0 | [PDF](guides/publication/manuals/MyScoutee_MCP_User_Guide_EN.pdf) |
| Microservices Guide | 1.4.1 | KVM laboratory / eight-service assemblies | [HTML source](guides/publication/manuals/myscoutee-microservices-guide-en.html) · [PDF](guides/publication/manuals/MyScoutee_Microservices_Guide_EN.pdf) |
| Native nginx Guide | MSC-127 | nginx 1.29.6 | [README](https://github.com/fssrepository/myscoutee-nginx) · [PDF](https://github.com/fssrepository/myscoutee-nginx/blob/master/output/pdf/MyScoutee_Nginx_Guide.pdf) |

The application manuals cover MyScoutee 1.4.1; the nginx guide covers the shared proxy extensions. The API/MCP guides distinguish verified development behavior from external-host qualification.

Editable manual sources and PDF build instructions are in
[`guides/publication/manuals`](guides/publication/manuals/README.md).

### Presentations

| Presentation | Version | PDF | PowerPoint |
|---|---:|---|---|
| MyScoutee Network | 1.0.0 | [PDF](guides/publication/presentations/network/MyScoutee_Network_Pitch_v1.0.0_EN.pdf) | [PPTX](guides/publication/presentations/network/MyScoutee_Network_Pitch_v1.0.0_EN.pptx) |
| MyScoutee Product | 1.0.0 | [PDF](guides/publication/presentations/product/MyScoutee_Product_Pitch_v1.0.0_EN.pdf) | [PPTX](guides/publication/presentations/product/MyScoutee_Product_Pitch_v1.0.0_EN.pptx) |

### Books

| Book | Version | English | Hungarian | Amazon |
|---|---:|---|---|---|
| [The Story, Part I — The City Between Us](guides/publication/story/books/trilogy/01-the-city-between-us/README.md) | 1.0.0 | [PDF](guides/publication/story/books/trilogy/01-the-city-between-us/MyScoutee_The_Story_Part_I_The_City_Between_Us_v1.0.0_EN.pdf) · [EPUB](guides/publication/story/books/trilogy/01-the-city-between-us/MyScoutee_The_Story_Part_I_The_City_Between_Us_v1.0.0_EN.epub) | [PDF](guides/publication/story/books/trilogy/01-the-city-between-us/MyScoutee_The_Story_Part_I_The_City_Between_Us_v1.0.0_HU.pdf) · [EPUB](guides/publication/story/books/trilogy/01-the-city-between-us/MyScoutee_The_Story_Part_I_The_City_Between_Us_v1.0.0_HU.epub) | [Kindle](https://www.amazon.com/dp/B0HFHHD2H7) |
| [The Story, Part II — The System Between Us](guides/publication/story/books/trilogy/02-the-system-between-us/README.md) | 1.0.0 | [PDF](guides/publication/story/books/trilogy/02-the-system-between-us/MyScoutee_The_Story_Part_II_The_System_Between_Us_v1.0.0_EN.pdf) · [EPUB](guides/publication/story/books/trilogy/02-the-system-between-us/MyScoutee_The_Story_Part_II_The_System_Between_Us_v1.0.0_EN.epub) | [PDF](guides/publication/story/books/trilogy/02-the-system-between-us/MyScoutee_The_Story_Part_II_The_System_Between_Us_v1.0.0_HU.pdf) · [EPUB](guides/publication/story/books/trilogy/02-the-system-between-us/MyScoutee_The_Story_Part_II_The_System_Between_Us_v1.0.0_HU.epub) | [Kindle](https://www.amazon.com/dp/B0HFHLG3TZ) |
| [A Match Is Not a Meeting](guides/publication/story/books/a-match-is-not-a-meeting/README.md) | 1.0.0 | [PDF](guides/publication/story/books/a-match-is-not-a-meeting/MyScoutee_A_Match_Is_Not_A_Meeting_v1.0.0_EN.pdf) | [PDF](guides/publication/story/books/a-match-is-not-a-meeting/MyScoutee_A_Match_Nem_Talalkozas_v1.0.0_HU.pdf) | — |

## Shared release dependencies

The shared Java modules, components, packaging helpers, E2E and QA helpers use
release **1.5.0**. Maven/npm versions and lockfiles are committed; nginx, MCP and Registry
base images are pinned to the released 1.5.0 digests. Application installer
releases have their own version history.

Java dependencies come from
[MyScoutee Base GitHub Packages](https://github.com/fssrepository/myscoutee-base/packages/3338318?version=1.5.0),
including the compatible `com.raxim.myscoutee.base:platform:1.5.0` BOM. Put `gpr.user` and
`gpr.key` in your private `~/.gradle/gradle.properties`; the token needs
`read:packages`. CI can instead provide `GITHUB_ACTOR` and `GITHUB_TOKEN`.
The optional `MYSCOUTEE_BASE_REPOSITORY` override selects an explicit Maven
repository for development.

The versioned `.npmrc` files select `https://npm.pkg.github.com` for
`@fssrepository`. Keep the registry token in your private `~/.npmrc`, then use
`npm ci` in each package directory. Credentials never belong in the repository.
Dev Compose mounts the private Gradle properties read-only. Docker builds use
the `github-packages` BuildKit secret; `MYSCOUTEE_GITHUB_PACKAGES_PROPERTIES`
selects a different private credentials file when needed.

## Registry and MCP Compose environments

Shared nginx and MCP implementations are consumed as versioned GHCR images,
not source submodules. Their source repositories own all common code and nginx
startup scripts. This application keeps its own `config/nginx/` configuration
and `config/mcp/product.json` / `contract.json`. Compose and KVM package these
inputs with the pinned common images; no C/C++ or Go build is needed.

The backend starts its own Registry and MCP services in the selected stack;
the sibling repositories' standalone `compose.yaml` files are not launched
implicitly. Select exactly one backend model for an invocation:

| Mode | Compose file | Registry / MCP image suffix | Automatic restart |
| --- | --- | --- | --- |
| Dev | `server/docker-compose-dev.yml` | `-dev` | Disabled |
| E2E | `server/docker-compose.e2e.yml` | `-e2e` | Disabled |
| Prod | `server/docker-compose-prod.yml` | `-prod` | `unless-stopped` |

Dev MCP uses `MCP_DEV_IMAGE`, E2E uses `MCP_E2E_IMAGE`, and production retains
`MCP_IMAGE` for the release tooling. Registry uses `LOCAL_REGISTRY_IMAGE`,
`REGISTRY_E2E_IMAGE`, and `REGISTRY_DEMO_IMAGE`, respectively. These independent
selectors prevent an exported production image setting from changing the dev
or E2E service. MCP always connects to `server` on its own stack's
network. Registry data volumes and deployment-client key/state paths are
separate across the three environments.

The source production model uses the `myscoutee-prod` project; dev retains
`server` and E2E uses `myscoutee-e2e`. Registry container names are `registry`,
`registry-e2e`, and `registry-demo`; MCP names are `mcp-dev`, `mcp-e2e`, and `mcp`.
Use Compose service names (`docker compose -f ... logs mcp`, for example) for
mode-specific lifecycle commands. Changes to existing container names take
effect on the next explicit Compose recreation.

The production application's Registry serves its isolated Explore/demo data
using a production image. The independent central Registry uses the sibling
repository's production model with demo seeding disabled. Installed backend
releases continue to use `config/packaging/compose/docker-compose.production.yml`
and their existing deployment tooling. Other legacy backend services still
have fixed container names and shared published ports; this separation does
not make whole dev/E2E/prod stacks concurrently runnable on one Docker host.

## Development release source

The dev Compose stack includes a local HTTPS `release-simulator` for release
discovery and actual package downloads. Existing configuration selects it in
development; production keeps GitHub. See the [local release fixture guide](tests/qa/categories/Operator/tools/OPERATOR-UPDATE-LOCAL-RELEASE.md#persistent-dev-compose-service)
for adding signed local packages and simulating interrupted downloads.

## Verification and project history

[Optional local SonarQube scans](https://github.com/fssrepository/myscoutee-sonarqube) run independently of
application startup, builds and tests, with separate backend, frontend,
components and microservices projects. This repository retains only
[analysis configuration](config/sonarqube/project.json); shared tooling lives in the
`myscoutee-sonarqube` sibling repository.

[QA records](tests/qa/QA_MATRIX.csv) ·
[Deployment qualification](https://github.com/fssrepository/myscoutee-backend/blob/81ca568c3197f6caa8f8d4522dd58594eb765818/guides/qualification/MSC117_118_LIVE_CHECKS.md) ·
[Microservices architecture and operations](guides/development/reference/service-composition.md) ·
[Project history and measurements](https://github.com/fssrepository/myscoutee-roadmap/tree/master/guides/statistics/myscoutee)
