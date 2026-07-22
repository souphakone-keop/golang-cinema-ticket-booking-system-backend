# Running with Docker

## Prerequisites

- [Docker Desktop](https://www.docker.com/products/docker-desktop/) installed and running
- A `.env` file in this folder with at least `MONGODB_URI` set (copy `.env` and fill in your own MongoDB connection string if you don't have one — Redis is provided automatically by `compose.yaml`, you don't need to set `REDIS_ADDR` yourself)

## 1. Start everything

From this folder, run:

```bash
docker compose up --build
```

This single command:
- builds the backend image from the Dockerfile
- starts Redis alongside it (used for seat locking + the booking-events queue)
- waits for Redis to report healthy before starting the backend
- reads all config (`MONGODB_URI`, `GOOGLE_CLIENT_ID`, `JWT_SECRET`, ...) from `.env`

Once it's running, the API is available at **http://localhost:8080**.

Check it's up:

```bash
curl http://localhost:8080/
# {"message":"Welcome to the Cinema Ticket Booking System API"}
```

## 2. Run it in the background instead

If you don't want the logs taking over your terminal:

```bash
docker compose up -d --build
```

View logs any time with:

```bash
docker compose logs -f backend
```

## 3. Stop everything

```bash
docker compose down
```

## Troubleshooting

**"port is already allocated" / "address already in use" on 8080**
Something else (a stray `go run .`, a leftover container, another app) is already using port 8080.

```bash
lsof -ti :8080          # see what's holding it
lsof -ti :8080 | xargs kill   # stop it, then retry docker compose up
```

**Backend container exits immediately / can't connect to MongoDB**
Check `MONGODB_URI` in `.env` is set and reachable — the backend fails fast (`log.Fatal`) if it can't connect on startup. Check logs with `docker compose logs backend`.

**Code changes don't show up**
`docker compose up` only rebuilds if you pass `--build`. If you edited `.go` files and just ran `docker compose up` without `--build`, you're still running the old image — add `--build`.

## Deploying the image elsewhere (optional, advanced)

If you want to build the image once and run it on another machine or a cloud provider without shipping the source code, push it to a registry.

**1. Build:**

```bash
docker build -t <your-registry>/golang-cinema-ticket-booking-system-backend .
```

If deploying to a cloud provider with a different CPU architecture than your dev machine (e.g. building on a Mac M1/M2 but deploying to amd64 cloud infra):

```bash
docker build --platform=linux/amd64 -t <your-registry>/golang-cinema-ticket-booking-system-backend .
```

**2. Push:**

```bash
docker push <your-registry>/golang-cinema-ticket-booking-system-backend
```

`<your-registry>` has to be a real registry you're logged into (e.g. `ghcr.io/<your-github-username>` or `docker.io/<your-dockerhub-username>`) — `myregistry.com` is just a placeholder, not a real destination.

**3. Run the pushed image directly** (instead of building from source):

```bash
docker run -p 8080:8080 --env-file .env \
  -e REDIS_ADDR=<redis-host>:6379 \
  <your-registry>/golang-cinema-ticket-booking-system-backend
```

See Docker's [getting started guide](https://docs.docker.com/go/get-started-sharing/) for more on registries.

### References
- [Docker's Go guide](https://docs.docker.com/language/golang/)
