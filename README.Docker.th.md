### วิธี build และรัน application

พร้อมแล้วให้รัน application ด้วยคำสั่ง:
`docker compose up --build`

Application จะพร้อมใช้งานที่ http://localhost:8080

### วิธี deploy application ขึ้น cloud

ก่อนอื่น build image ก่อน เช่น: `docker build -t myapp .`
ถ้า cloud ที่จะ deploy ใช้ CPU architecture ต่างจากเครื่อง dev ของเรา (เช่น dev บน Mac M1 แต่ cloud provider เป็น amd64)
ต้อง build image ให้ตรงกับ architecture นั้นด้วย เช่น:
`docker build --platform=linux/amd64 -t myapp .`

จากนั้น push ขึ้น registry เช่น `docker push myregistry.com/myapp`

ดูรายละเอียดเพิ่มเติมเรื่อง build และ push ได้ที่เอกสาร [getting started](https://docs.docker.com/go/get-started-sharing/) ของ Docker

### อ้างอิง
* [Docker's Go guide](https://docs.docker.com/language/golang/)
