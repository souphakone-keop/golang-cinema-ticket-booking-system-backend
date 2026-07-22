# วิธีรันด้วย Docker

## สิ่งที่ต้องมีก่อน

- ติดตั้งและเปิด [Docker Desktop](https://www.docker.com/products/docker-desktop/) ไว้แล้ว
- มีไฟล์ `.env` ในโฟลเดอร์นี้ ตั้งค่า `MONGODB_URI` ไว้อย่างน้อย (ถ้ายังไม่มี MongoDB ของตัวเอง ก็ก็อปปี้ `.env` แล้วใส่ connection string ของตัวเอง — ส่วน Redis ไม่ต้องตั้งเอง `compose.yaml` เตรียมให้แล้ว)

## 1. รันทั้งระบบ

รันจากโฟลเดอร์นี้:

```bash
docker compose up --build
```

คำสั่งเดียวนี้จะ:
- build image ของ backend จาก Dockerfile
- รัน Redis คู่กันให้อัตโนมัติ (ใช้ทำ seat lock + booking-events queue)
- รอให้ Redis พร้อมใช้งานจริงก่อน ค่อยเริ่ม backend
- อ่าน config ทั้งหมด (`MONGODB_URI`, `GOOGLE_CLIENT_ID`, `JWT_SECRET`, ...) จาก `.env` ให้เอง

พอรันเสร็จ เข้าใช้งาน API ได้ที่ **http://localhost:8080**

เช็คว่าติดขึ้นจริงไหม:

```bash
curl http://localhost:8080/
# {"message":"Welcome to the Cinema Ticket Booking System API"}
```

## 2. รันแบบ background (ไม่บล็อก terminal)

ถ้าไม่อยากให้ log เต็มหน้าจอ terminal:

```bash
docker compose up -d --build
```

ดู log ย้อนหลังได้ตลอดเวลาด้วย:

```bash
docker compose logs -f backend
```

## 3. หยุดทั้งระบบ

```bash
docker compose down
```

## แก้ปัญหาที่เจอบ่อย

**"port is already allocated" / "address already in use" ที่พอร์ต 8080**
มีอย่างอื่นใช้พอร์ต 8080 อยู่แล้ว (เช่น `go run .` ที่ค้างอยู่, container เก่าที่ยังไม่ได้ปิด, แอปอื่น)

```bash
lsof -ti :8080                 # ดูว่าอะไรถือพอร์ตอยู่
lsof -ti :8080 | xargs kill    # ปิดทิ้ง แล้วลอง docker compose up ใหม่
```

**Container ของ backend ปิดตัวเองทันที / ต่อ MongoDB ไม่ได้**
เช็ค `MONGODB_URI` ใน `.env` ว่าตั้งไว้ถูกและเชื่อมต่อได้จริง — backend จะหยุดทำงานทันที (`log.Fatal`) ถ้าต่อ MongoDB ไม่ได้ตอน startup เช็ค log ด้วย `docker compose logs backend`

**แก้โค้ดแล้วไม่เห็นการเปลี่ยนแปลง**
`docker compose up` จะ rebuild ให้ก็ต่อเมื่อใส่ `--build` เท่านั้น ถ้าแก้ไฟล์ `.go` แล้วรัน `docker compose up` เฉยๆ โดยไม่มี `--build` จะยังใช้ image เก่าอยู่ — ต้องใส่ `--build` ทุกครั้งที่แก้โค้ด

## Deploy image ไปที่ registry (ไม่บังคับ ขั้นสูง)

ถ้าอยาก build image ครั้งเดียวแล้วเอาไปรันบนเครื่องอื่นหรือ cloud โดยไม่ต้องส่งซอร์สโค้ดไปด้วย ให้ push ขึ้น registry เช่น GitHub Container Registry (ghcr.io)

**1. สร้าง token สำหรับ login** (ทำครั้งแรกครั้งเดียว)

ไปที่ `https://github.com/settings/tokens` → สร้าง token ใหม่ (classic) → ติ๊ก scope **`write:packages`**

**2. Login**

```bash
docker login ghcr.io -u <username GitHub ของคุณ>
```
ใส่ token ที่สร้างไว้ตอน prompt ขอ password

**3. Build**

```bash
docker build -t ghcr.io/<username>/golang-cinema-ticket-booking-system-backend .
```

ถ้า deploy ไป cloud ที่ CPU architecture ต่างจากเครื่อง dev (เช่น dev บน Mac M1/M2 แต่ cloud เป็น amd64):

```bash
docker build --platform=linux/amd64 -t ghcr.io/<username>/golang-cinema-ticket-booking-system-backend .
```

**4. Push**

```bash
docker push ghcr.io/<username>/golang-cinema-ticket-booking-system-backend
```

**5. คนอื่นดึงไปรันได้เลยด้วย**

```bash
docker pull ghcr.io/<username>/golang-cinema-ticket-booking-system-backend:latest
```

(ต้องตั้ง package เป็น **Public** ใน GitHub Package settings ก่อน ไม่งั้นต้อง `docker login` ก่อนถึงจะ pull ได้)

**6. รัน image ที่ push ไปแล้วโดยตรง** (ไม่ต้อง build จากซอร์สอีก):

```bash
docker run -p 8080:8080 --env-file .env \
  -e REDIS_ADDR=<redis-host>:6379 \
  ghcr.io/<username>/golang-cinema-ticket-booking-system-backend
```

ดูรายละเอียดเพิ่มเติมเรื่อง registry ได้ที่ [getting started guide](https://docs.docker.com/go/get-started-sharing/) ของ Docker

### อ้างอิง
- [Docker's Go guide](https://docs.docker.com/language/golang/)
