# Distributed URL Shortener

Create short links, copy them from the dashboard, and see which database shard stores each link and which backend served the dashboard.

## Run it on Windows

Open PowerShell in this folder with Docker Desktop running.

```powershell
$env:API_KEY = [Guid]::NewGuid().ToString('N')
docker compose up --build -d --wait
```

Open the [dashboard](http://127.0.0.1:8095) and connect with that key. You can also put `API_KEY=<your-key>` in the project's ignored `.env` file for later runs. `SHORTENER_PORT` overrides the default port 8095.

## Architecture

```mermaid
flowchart LR
    Client --> Gateway["NGINX API gateway"]
    Gateway --> A["Go backend A"]
    Gateway --> B["Go backend B"]
    A & B --> Redis["Redis cache and rate limits"]
    A & B --> Shard0["PostgreSQL shard 0"]
    A & B --> Shard1["PostgreSQL shard 1"]
```

- **Gateway and load balancing.** NGINX publishes the local port and distributes requests across both Go containers. It retries eligible requests against the other backend after transport failures.
- **Sharding.** Both backends take the first byte of a short code's SHA-256 hash modulo two to select a PostgreSQL instance. The two shards have independent persistent volumes. Changing the shard mapping requires a data migration.
- **Caching.** A redirect first looks up the code in Redis. A cache miss queries just its shard and caches the destination for five minutes.
- **Rate limits.** A Redis script atomically updates one-minute counters shared by both backends. Each client IP gets 20 create requests, 120 overview requests, and 120 redirects per window. A blocked request gets `429` and a `Retry-After` header. The gateway sets the client IP itself. If Redis cannot enforce the shared limit, protected routes and redirects return `503`.

## API

| Method | Path | Result |
|---|---|---|
| GET | `/` | Dashboard |
| GET | `/healthz` | Backend, Redis, and PostgreSQL readiness |
| POST | `/api/links` | Create a short link from a JSON object with a `url` field |
| GET | `/api/overview` | Shard totals and the 25 most recent links across both shards |
| GET | `/r/{code}` | Redirect to the saved destination |

Both `/api/` routes use an `Authorization: Bearer <API_KEY>` header. The short link itself is public.

```powershell
$base = 'http://127.0.0.1:8095'
$headers = @{ Authorization = "Bearer $env:API_KEY" }
$link = Invoke-RestMethod "$base/api/links" -Method Post -Headers $headers -ContentType 'application/json' -Body '{"url":"https://example.com/"}'
curl.exe -sS -D - -o NUL "$base$($link.path)"
curl.exe -sS -D - -o NUL "$base$($link.path)"
```

The redirect headers expose the handling instance in `X-Backend` and the lookup result in `X-Cache`. Compare `MISS` on the first redirect with `HIT` on the second.

`go test ./...` runs the Go checks. Use `docker compose down` to stop the stack and keep the saved links.

## AWS deployment

Run the same stack on an EC2 Ubuntu host with Docker and the Compose plugin. The AWS override adds Caddy for HTTPS and lets NGINX accept the client IP only from Caddy. Configure the security group to allow HTTP and HTTPS, and restrict SSH to the deployment workstation.

Add a fresh `API_KEY` and the EC2 `PUBLIC_IPV4` to the ignored `.env` on the host, then start the services.

```sh
docker compose -f compose.yaml -f compose.aws.yaml up --build -d --wait
```

The dashboard is available at `https://<public-ip>/`. If EC2 assigns a new public IP after a stop and start, update `PUBLIC_IPV4` and reapply Compose so Caddy can obtain a certificate for the new address. PostgreSQL data remains in the instance's Docker volumes while its disk is preserved.

Check the AWS account plan before launching. AWS uses credits for eligible Free-plan resources and suspends the account when its credits or Free plan period end. This Compose configuration has no account-level spending cap. AWS Budgets notifications can lag behind usage. [AWS Free plan terms](https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/free-tier.html) · [AWS Budgets](https://docs.aws.amazon.com/cost-management/latest/userguide/budgets-managing-costs.html)
