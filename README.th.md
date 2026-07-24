# Cinema Ticket Booking System — Backend (ภาษาไทย)

Backend API สำหรับระบบจองตั๋วหนัง เขียนด้วยภาษา Go โชว์ผังที่นั่งแบบ real-time
(ผ่าน WebSocket) ให้ผู้ใช้ล็อกอินด้วย Google หรืออีเมล/รหัสผ่าน และมี admin
dashboard ให้แอดมินจัดการหนัง รอบฉาย และการจอง

**เทคโนโลยีที่ใช้:** Go, [Gin](https://gin-gonic.com/) (HTTP framework),
MongoDB (ฐานข้อมูลหลัก), Redis (ล็อกที่นั่ง + message queue)

👉 ถ้าต้องการรันโปรเจกต์จริงบนเครื่อง local หรือผ่าน Docker ดูที่
[`README.Docker.th.md`](README.Docker.th.md) — ไฟล์นี้เน้นอธิบายว่าระบบ
ออกแบบมาอย่างไรและทำไม

(Read the English version at [`README.md`](README.md))

## สารบัญ

1. [ขั้นตอนการจองที่นั่ง 1 ครั้ง แบบครบวงจร](#ขั้นตอนการจองที่นั่ง-1-ครั้ง-แบบครบวงจร)
2. [Lock Strategy](#lock-strategy) — โจทย์หลักที่ระบบนี้ต้องแก้
3. [Message Queue](#message-queue)
4. [Auth](#auth)
5. [Admin Dashboard](#admin-dashboard)
6. [API Endpoints](#api-endpoints) — รายการ route ทั้งหมด

## ขั้นตอนการจองที่นั่ง 1 ครั้ง แบบครบวงจร

1. ผู้ใช้เปิดหน้ารอบฉาย → ผังที่นั่งโหลดผ่าน WebSocket และอัปเดตแบบ real-time
   ทันทีที่คนอื่น lock/release/จองที่นั่ง
2. ผู้ใช้กดเลือกที่นั่ง → `POST /seats/:seatId/lock` จองที่นั่งนั้นให้เป็นของ
   เขาชั่วคราว 5 นาที (ดู [Lock Strategy](#lock-strategy))
3. ผู้ใช้จ่ายเงิน → `POST /bookings/confirm` เช็คซ้ำว่า lock ยังเป็นของเขาอยู่
   จริง แล้วเปลี่ยนที่นั่งเป็น `BOOKED` แบบถาวร
4. ถ้าไม่จ่ายเงิน ระบบพื้นหลังจะปล่อยที่นั่งกลับมาเองอัตโนมัติหลังผ่านไป 5 นาที
   (ดู [reaper](#ถ้าไม่มีใครจ่ายเงิน-internalreaper))

## Lock Strategy

นี่คือโจทย์การออกแบบหลักของระบบ: **เมื่อมีผู้ใช้หลายคนพยายามจองที่นั่งเดียวกัน
พร้อมกัน ต้องมีคนชนะแค่ 1 คนเท่านั้น — ห้ามไม่มีคนได้เลย และห้ามได้พร้อมกันมากกว่า 1 คน**

### ทำไมใช้ Redis ไม่ใช่ MongoDB transaction

MongoDB ก็บังคับเรื่องนี้ได้เหมือนกัน (เช่น unique index บน `(showtime_id,
seat_code)` บวกกับเช็ค status) แต่การจับจองที่นั่งไม่ใช่แค่ "ใครเขียนก่อนชนะ"
เท่านั้น — มันคือ **การจับจองชั่วคราวที่มีเวลาหมดอายุ**: ผู้ใช้เลือกที่นั่ง แล้วมีเวลา
จำกัดเวลาให้จ่ายเงิน (ตอนนี้คือ `SeatLockTTL` = 5 นาที) ถ้าไม่จ่ายภายในเวลานั้น ที่นั่งต้องปล่อยกลับมาเองโดยอัตโนมัติ
โดยไม่ต้องมีใคร poll เช็คตลอดเวลา ซึ่งนี่คือสิ่งที่ Redis `SET key value NX PX
<ttl>` ให้มาแบบครบในคำสั่งเดียว — acquire แบบ atomic พร้อม expiry ในการเรียก
ครั้งเดียว ถ้าจะทำ TTL แบบนี้ด้วย MongoDB อย่างเดียว ต้องเขียน sweeper แยกมาคอย
เช็ค expiry เอง ซึ่งเป็นงานที่ Redis ทำให้ฟรีอยู่แล้วโดยไม่ได้อะไรเพิ่มขึ้นเลย

### วิธี acquire lock (`internal/lock/lock.go`)

```
AcquireSeatLock(seatID, userID):
    SET lock:seat:{seatID} {userID} NX PX 300000
```

`SET ... NX` เป็น atomic *ภายใน Redis เอง* — ไม่มีช่องว่างระหว่าง "เช็คก่อน
แล้วค่อยตั้งค่า" ให้ request 2 ตัวที่มาพร้อมกันหลุดผ่านไปพร้อมกันได้ Redis
ประมวลผลคำสั่งแบบ single-threaded ดังนั้นเมื่อ user 2 คนยิง
`POST /seats/:seatId/lock` ที่นั่งเดียวกันพร้อมกันเป๊ะ Redis ก็ยังคง serialize
ให้อยู่ดี: มีแค่ `SET NX` ตัวเดียวที่สำเร็จ อีกตัวได้ `false` กลับมาทันที แล้ว
handler จะตอบ `409 Conflict` กลับไป ไม่มีทางเกิด double booking ในชั้นนี้ได้เลย
— ไม่ต้องพึ่งพาว่าโค้ดฝั่ง application จะจับจังหวะได้ถูกต้องหรือไม่

ค่าที่เก็บใน lock คือ user ID ของคนที่ acquire ได้ (ใช้เป็น token พิสูจน์ความ
เป็นเจ้าของ) ไม่ใช่แค่ placeholder เฉยๆ — เรื่องนี้สำคัญตอน release

### Release lock อย่างปลอดภัย (race condition ของ check-then-delete)

ถ้าเขียน unlock แบบไร้เดียงสา (`GET` ค่ามาเช็คว่าเป็นของเราไหม แล้วค่อย `DEL`)
จะมี race condition แบบนี้:

1. Lock ของ User A หมดอายุ (TTL หมด) ในจังหวะเดียวกับที่เขากด "ยกเลิก"
2. User B รีบ acquire ที่นั่งที่เพิ่งว่างทันที
3. คำสั่ง `DEL` ของ User A ที่มาช้ามาทำงาน — และไปลบ lock ของ **User B**
   แทนที่จะเป็นของตัวเองที่หายไปแล้ว

`ReleaseSeatLock` ปิดช่องโหว่นี้ด้วย Lua script (`releaseScript`) ที่รันแบบ
atomic บนฝั่ง Redis server เอง: จะลบ key ก็ต่อเมื่อค่าปัจจุบันยังตรงกับ token
ของผู้เรียกเท่านั้น ถ้ามีคนอื่นแย่งที่นั่งไปแล้วระหว่างนั้น การลบจะกลายเป็น
no-op แทนที่จะไปขโมย lock ของคนอื่น

### ถ้าไม่มีใครจ่ายเงิน (`internal/reaper/`)

Redis TTL หมดอายุแบบเงียบๆ — ไม่มีอะไรไปบอก MongoDB หรือ client ที่เชื่อมต่อ
WebSocket อยู่ว่า lock หายไปแล้ว ดังนั้น MongoDB จึงถูกใช้เป็น *กระจกสะท้อน*
สถานะ lock (`seats.status = LOCKED`, `locked_by`, `lock_expires_at`) ที่เขียน
ทันทีหลัง Redis lock สำเร็จ เพื่อวัตถุประสงค์แสดงผล/query เท่านั้น — Redis ยัง
คงเป็น source of truth ตัวจริงว่า lock ยังอยู่หรือไม่

Reaper ที่รันเป็น background (`internal/reaper/reaper.go`) จะ poll ทุก 10
วินาที หาที่นั่งที่ยังมีสถานะ `LOCKED` ใน MongoDB แต่เลย `lock_expires_at` ไป
แล้ว แล้วทำสิ่งนี้กับแต่ละที่นั่ง:
1. เปลี่ยนสถานะกลับเป็น `AVAILABLE` ใน MongoDB
2. เขียน audit log เหตุการณ์ `BOOKING_TIMEOUT`
3. broadcast การเปลี่ยนแปลงผ่าน WebSocket ให้ผังที่นั่งทุกคนที่เชื่อมต่ออยู่
   อัปเดตโดยไม่ต้อง refresh

หมายความว่าผังที่นั่งจะ self-heal กลับมาถูกต้องภายในประมาณ 10 วินาทีหลัง lock
หมดอายุ แม้ไม่มีใครกด unlock เองเลยก็ตาม

### การยืนยันการจอง (`internal/handler/booking.go`)

`POST /bookings/confirm` จะตรวจสอบซ้ำก่อนว่าผู้เรียก *ยังคง* ถือ lock ของทุก
ที่นั่งในคำขออยู่จริง (`IsSeatLockedByUser`) ก่อนจะทำอะไรต่อ — เพราะ lock
อาจหมดอายุหรือถูกแย่งไปแล้วระหว่างที่ user อยู่หน้าจอชำระเงิน ถ้าทุกที่นั่งผ่าน
การตรวจสอบเท่านั้นถึงจะทำต่อ:
1. บันทึกเอกสาร `Booking`
2. ปล่อย Redis lock ของแต่ละที่นั่ง
3. เปลี่ยนสถานะที่นั่งเป็น `BOOKED` ใน MongoDB ถาวร (ไม่มี TTL — ที่นั่งที่จอง
   แล้วไม่มีวันหมดอายุเองเหมือน lock)
4. เขียน audit log `BOOKING_SUCCESS` ต่อที่นั่ง
5. broadcast `SeatUpdate(BOOKED)` ผ่าน WebSocket
6. publish event `booking_confirmed` เข้า Redis Streams queue (ดูหัวข้อ
   ล่างนี้) เพื่อให้งานแจ้งเตือนทำงานแยกออกจาก request path

ถ้าที่นั่งไหน lock หายไปหรือถูกคนอื่นถือไปแล้ว การจองทั้งหมดจะถูกปฏิเสธ
(`409`) แทนที่จะจองสำเร็จบางส่วน — จองได้ครบทุกที่นั่งที่ขอ หรือไม่ได้เลย

### สรุป state machine

```
AVAILABLE --(SET NX สำเร็จ)--> LOCKED --(ชำระเงินสำเร็จ)--> BOOKED
                                  |
                                  +--(TTL หมดอายุ, reaper กวาด)--> AVAILABLE
                                  |
                                  +--(user ยกเลิก, ReleaseSeatLock)--> AVAILABLE
```

## Message Queue

การยืนยันการจองจะ publish event `booking_confirmed` เข้า Redis Stream
(`internal/mq/`) แทนที่จะทำงานแจ้งเตือนแบบ inline บน request path เลย
Background consumer (เริ่มทำงานใน `main.go` ใช้ pattern เดียวกับ reaper) จะ
อ่าน stream ผ่าน consumer group (`XREADGROUP`) แล้วประมวลผลแต่ละ event —
ตอนนี้เป็น mock notification log และจะ acknowledge (`XACK`) ก็ต่อเมื่อ
ประมวลผลสำเร็จแล้วเท่านั้น ทำให้ถ้า consumer crash กลางทาง event จะถูกส่งซ้ำ
แทนที่จะหายไปเงียบๆ

เลือกใช้ Redis Streams แทนการเพิ่ม broker แยก (RabbitMQ/Kafka) เพราะ Redis
เป็น dependency หลักของระบบ lock อยู่แล้ว — ไม่ต้องเพิ่ม infrastructure ใหม่
และยังได้การรับประกันความทนทาน (durability) จาก consumer group เหมือนกับ MQ
"ของจริง" สำหรับ use case นี้

## Auth

- `POST /auth/google` — verify Google ID token จริง (ลายเซ็น, วันหมดอายุ,
  audience) แล้วหา/สร้าง user
- `POST /auth/login` / `POST /users` — email+password, hash ด้วย bcrypt
- ทั้งสองแบบออก JWT (อายุ 7 วัน) route ที่ต้องป้องกันจะอ่าน `Authorization:
  Bearer <token>` (`internal/auth/middleware.go`) แล้วดึง `user_id` จาก
  token ที่ verify แล้ว — ไม่เชื่อค่าจาก request body เด็ดขาด
- `RequireRole(model.RoleAdmin)` ป้องกัน route `/admin/*` ทั้งหมด; การสมัคร
  สมาชิกเองได้ role `USER` เสมอ ไม่มีทางให้ client กำหนดเองได้

## Admin Dashboard

- `GET /admin/bookings` — filter ได้ด้วย `user_id`, `showtime_id`,
  `status`, `from`/`to` (ช่วงวันที่ created_at)
- `GET /admin/audit-logs` — filter ได้ด้วย `user_id`, `event_type`
- `DELETE /admin/reset` — ล้างข้อมูลทั้งหมด (dev/demo เท่านั้น)

ทั้ง 3 endpoint นี้ต้องมี JWT ที่ authenticate แล้วและเป็น role `ADMIN` เท่านั้น

### Audit log events (`model.EventType`)

ทุกครั้งที่สถานะที่นั่งเปลี่ยน จะมีการเขียนบันทึกลง collection `audit_logs`
ซึ่งดูได้ผ่าน `GET /admin/audit-logs`:

| Event | เกิดขึ้นเมื่อ | เขียนจาก |
| --- | --- | --- |
| `BOOKING_SUCCESS` | การจองสำเร็จและที่นั่งเปลี่ยนเป็น `BOOKED` | `internal/handler/booking.go` |
| `BOOKING_TIMEOUT` | reaper กวาดที่นั่งที่ lock TTL หมดอายุโดยไม่มีการจ่ายเงิน | `internal/reaper/reaper.go` |
| `SEAT_RELEASED` | ผู้ใช้กด cancel/unlock ที่นั่งที่ตัวเองถืออยู่เอง | `internal/handler/seat.go` |
| `SYSTEM_ERROR` | พยายาม acquire lock แต่ล้มเหลวเพราะมีผู้ใช้อีกคนถือ lock ของที่นั่งนั้นอยู่ก่อนแล้ว (แพ้การแข่งขัน `SET NX` ใน Redis) | `internal/handler/seat.go` (`LockSeat`) |

ชื่อ `SYSTEM_ERROR` ค่อนข้างสื่อผิดจาก schema เดิม — จริงๆ ไม่ใช่ error ของ
server แต่คือ lock conflict ระหว่างผู้ใช้ 2 คนที่จองพร้อมกัน แต่ละ entry
ยังถูก broadcast แบบ live ให้ admin ผ่าน audit WebSocket hub (`AuditHub`)
ด้วย

## API Endpoints

🔒 = ต้องแนบ `Authorization: Bearer <jwt>` มาด้วย, 🔒👑 = ต้องเป็น role `ADMIN` ด้วย

### Auth

| Method | Path | คำอธิบาย |
| --- | --- | --- |
| POST | `/auth/google` | ล็อกอินด้วย Google ID token |
| POST | `/auth/login` | ล็อกอินด้วยอีเมล + รหัสผ่าน |

### Users

| Method | Path | คำอธิบาย |
| --- | --- | --- |
| POST | `/users` | สมัครสมาชิกใหม่ |
| GET | `/users` | ดูรายชื่อผู้ใช้ทั้งหมด |
| GET | `/users/:id` | ดูข้อมูลผู้ใช้คนเดียว |
| PUT 🔒 | `/users/:id` | แก้ไขข้อมูลผู้ใช้ |
| DELETE | `/users/:id` | ลบผู้ใช้ |

### Movies

| Method | Path | คำอธิบาย |
| --- | --- | --- |
| POST 🔒👑 | `/movies` | เพิ่มหนังใหม่ |
| GET | `/movies` | ดูรายชื่อหนังทั้งหมด |
| PUT 🔒👑 | `/movies/:id` | แก้ไขข้อมูลหนัง |
| DELETE 🔒👑 | `/movies/:id` | ลบหนัง |

### Showtimes (รอบฉาย)

| Method | Path | คำอธิบาย |
| --- | --- | --- |
| POST 🔒👑 | `/showtimes` | สร้างรอบฉาย |
| POST 🔒👑 | `/showtimes/bulk` | สร้างหลายรอบฉายพร้อมกัน |
| GET | `/showtimes` | ดูรายการรอบฉาย |
| DELETE 🔒👑 | `/showtimes/:id` | ลบรอบฉาย |

### Seats & Booking (ที่นั่งและการจอง)

| Method | Path | คำอธิบาย |
| --- | --- | --- |
| POST | `/seats` | สร้างที่นั่ง 1 ที่ |
| POST 🔒👑 | `/showtimes/:showtimeId/seats/generate` | สร้างผังที่นั่งทั้งหมดของรอบฉายอัตโนมัติ |
| GET | `/showtimes/:showtimeId/seats` | ดูผังที่นั่งของรอบฉาย |
| POST 🔒 | `/seats/:seatId/lock` | จองที่นั่งไว้ชั่วคราว 5 นาที |
| POST 🔒 | `/seats/:seatId/unlock` | ปล่อยที่นั่งที่ตัวเองถืออยู่ |
| POST 🔒 | `/bookings/confirm` | จ่ายเงินและยืนยันที่นั่งที่ล็อกไว้ทั้งหมด |
| GET 🔒 | `/bookings/me` | ดูรายการจองของตัวเอง |

### Admin

| Method | Path | คำอธิบาย |
| --- | --- | --- |
| GET 🔒👑 | `/admin/bookings` | ดู/filter การจองทั้งหมด |
| GET 🔒👑 | `/admin/audit-logs` | ดู/filter audit log |
| PUT 🔒👑 | `/admin/users/:id/role` | เปลี่ยน role ของผู้ใช้ |
| DELETE 🔒👑 | `/admin/reset` | ล้างข้อมูลทั้งหมด (dev/demo เท่านั้น) |

### Real-time (WebSocket)

| Path | คำอธิบาย |
| --- | --- |
| `/ws/showtimes/:showtimeId` | อัปเดตผังที่นั่งแบบ real-time ของรอบฉายนั้น |
| `/ws/admin/audit-logs` | audit log แบบ live (สำหรับ admin dashboard) |
