# รายงานสรุปการแก้ไขใน `erp-api-v2`

- **Repository:** `d:\Programing\erp\erp\erp-api-v2`
- **Base commit (HEAD):** `e54bc82` (`feat: add automated deployment workflow for production API`)
- **วันที่จัดทำรายงาน:** 2026-12-20
- **จำนวนไฟล์ที่มีการเปลี่ยนแปลง:**
  - แก้ไข (Modified): **24 ไฟล์** (`+315 / -50` บรรทัด)
  - สร้างใหม่ (Untracked): **1 ไฟล์** (`internal/repository/postgres/creator_lookup.go`, 37 บรรทัด)

---

## 1. ภาพรวมของการแก้ไข (Summary)

การแก้ไขรอบนี้เป็นการเพิ่มระบบ **บันทึกและแสดงข้อมูลผู้สร้างรายการ (`created_by` / `created_by_name`)** โดยอ้างอิงจาก `users.id` (ดึงจาก JWT middleware `c.Locals("userID")`) ให้กับ **4 โมดูลหลัก**:

1. **Order** (`orders`)
2. **Invoice** (`invoices`)
3. **Customer** (`customers`)
4. **Sales Return** (`sales_returns`)

รวมถึง:
- ปรับ schema / pre-migration ของ `sales_returns.created_by` จาก `varchar` เดิมเป็น `created_by_legacy` เพื่อรองรับ `created_by` ชนิด `bigint` (`*uint`) ที่อ้างอิง `users.id`
- เพิ่ม helper กลาง `fetchCreatorNamesByRowID` สำหรับ `LEFT JOIN users` เพื่อแปลง `created_by` เป็นชื่อผู้ใช้งาน (`name` → `firstname lastname` → `email`)
- แก้ไขอักขระภาษา/สัญลักษณ์เพี้ยน (UTF-8 mojibake) ใน `workspace_handler.go` (`â€”` → `—`, `â€“` → `–`)

---

## 2. สรุปไฟล์ที่เปลี่ยนแปลงแยกตาม Layer

### 2.1 Bootstrap / Migration
| ไฟล์ | สถานะ | รายละเอียด |
| :--- | :--- | :--- |
| `cmd/api/main.go` | Modified (`+28`) | เพิ่ม SQL `DO $$ ... $$` สำหรับ PostgreSQL ก่อน `db.AutoMigrate(...)` เพื่อตรวจสอบและ rename คอลัมน์เดิม `sales_returns.created_by` (ที่เป็น `character varying`, `text`, หรือ `character`) ไปเป็น `created_by_legacy` หากยังไม่มีคอลัมน์ดังกล่าว เพื่อป้องกันข้อมูลเดิมสูญหายก่อนสร้าง `created_by` ชนิด `bigint` |

### 2.2 Domain Layer (`internal/domain/`)
| ไฟล์ | สถานะ | รายละเอียด |
| :--- | :--- | :--- |
| `internal/domain/customer/entity.go` | Modified (`+2`) | เพิ่ม `CreatedBy *uint` (`gorm:"column:created_by;index"`) และ `CreatedByName string` (`gorm:"-"`) |
| `internal/domain/invoice/entity.go` | Modified (`+2`) | เพิ่ม `CreatedBy *uint` (`gorm:"column:created_by;index"`) และ `CreatedByName string` (`gorm:"-"`) |
| `internal/domain/order/entity.go` | Modified (`+6/-2`) | เพิ่ม `CreatedBy *uint` (`gorm:"column:created_by;index"`) และ `CreatedByName string` (`gorm:"-"`) |
| `internal/domain/salesreturn/entity.go` | Modified (`+4/-1`) | เปลี่ยน `CreatedBy` จาก `string` เป็น `*uint` (`gorm:"column:created_by;index"`), เพิ่ม `CreatedByLegacy string` (`json:"-" gorm:"column:created_by_legacy;size:100"`) และ `CreatedByName string` (`json:"created_by_name" gorm:"-"`) |

### 2.3 Repository Layer (`internal/repository/postgres/`)
| ไฟล์ | สถานะ | รายละเอียด |
| :--- | :--- | :--- |
| `internal/repository/postgres/creator_lookup.go` | **New** (`+37`) | เพิ่มฟังก์ชัน `fetchCreatorNamesByRowID(db, ctx, tableName, rowIDs)` ทำ `LEFT JOIN users u ON u.id = <table>.created_by` คืนค่า `map[uint]string` ตามลำดับความสำคัญ: `u.name` → `u.firstname || ' ' || u.lastname` → `u.email` |
| `internal/repository/postgres/customer_repository.go` | Modified (`+32/-1`) | เพิ่ม `populateCreatorNames` (เรียก `fetchCreatorNamesByRowID`) ใน `FindByID`, `FindByCode`, `FindAll`, `FindAllForWorkspace` |
| `internal/repository/postgres/invoice_repository.go` | Modified (`+29/-1`) | เพิ่ม `populateCreatorNames` (เรียก `fetchCreatorNamesByRowID`) ใน `FindByID`, `FindByOrderID`, `FindByOrderRef`, `FindByInvoiceNo`, `FindAll` |
| `internal/repository/postgres/order_repository.go` | Modified (`+65/-3`) | เพิ่ม `populateCreatedByNames` (query `LEFT JOIN users` แยกเอง พร้อม deduplicate ID ด้วย `seen` map) ใน `FindByID`, `FindAll`, `FindByRef`, `FindAllForSales` |
| `internal/repository/postgres/salesreturn_repository.go` | Modified (`+27`) | เพิ่ม `populateCreatorNames` (เรียก `fetchCreatorNamesByRowID`) ใน `FindByID`, `FindByReturnNo`, `FindAll` พร้อม fallback ใช้ `CreatedByLegacy` หากไม่พบชื่อจาก `users` |

### 2.4 Usecase Layer (`internal/usecase/`)
| ไฟล์ | สถานะ | รายละเอียด |
| :--- | :--- | :--- |
| `internal/usecase/customer/usecase.go` | Modified (`+7`) | เพิ่ม `CreatedBy *uint` ใน `CreateInput`, บันทึกค่าลง entity และ reload ผ่าน `FindByID` เพื่อเติม `CreatedByName` หลังสร้าง |
| `internal/usecase/customer/workspace.go` | Modified (`+2`) | เพิ่ม `CreatedBy *uint` ใน `WorkspaceCreateInput` และส่งค่าไปยัง entity `Customer` |
| `internal/usecase/invoice/usecase.go` | Modified (`+20/-4`) | เพิ่ม `CreatedBy *uint` ใน `CreateInvoiceFromOrderInput`, เพิ่ม variadic parameter `createdBy ...*uint` ใน `CreateFromSalesOrderRef`, และ reload ผ่าน `FindByID` เพื่อเติม `CreatedByName` หลังสร้าง |
| `internal/usecase/order/usecase.go` | Modified (`+13/-4`) | เพิ่ม `CreatedBy *uint` ใน `CreateOrderInput`, บันทึกค่าลง entity และ reload ผ่าน `FindByID` เพื่อเติม `CreatedByName` หลังสร้าง (พร้อมปรับบรรทัดว่างเล็กน้อย) |
| `internal/usecase/salesreturn/usecase.go` | Modified (`+2/-1`) | เปลี่ยน `CreateReturnInput.CreatedBy` จาก `string` เป็น `*uint` |

### 2.5 Delivery Layer — Handlers (`internal/delivery/http/handler/`)
| ไฟล์ | สถานะ | รายละเอียด |
| :--- | :--- | :--- |
| `internal/delivery/http/handler/customer_handler.go` | Modified (`+6`) | อ่าน `userID` จาก `c.Locals("userID")` และส่งเป็น `CreatedBy` เข้า `usecase.Create` |
| `internal/delivery/http/handler/invoice_handler.go` | Modified (`+8/-1`) | อ่าน `userID` จาก `c.Locals("userID")` และส่งเป็น `CreatedBy` เข้า `usecase.CreateFromOrder` |
| `internal/delivery/http/handler/order_handler.go` | Modified (`+6`) | อ่าน `userID` จาก `c.Locals("userID")` และส่งเป็น `CreatedBy` เข้า `usecase.Create` |
| `internal/delivery/http/handler/salesreturn_handler.go` | Modified (`+12/-6`) | เลิกอ่าน `c.Locals("username")` (fallback `"System"`) เปลี่ยนเป็นอ่าน `userID` จาก `c.Locals("userID")` และส่งเป็น `CreatedBy *uint` เข้า `usecase.Create` |
| `internal/delivery/http/handler/workspace_customer.go` | Modified (`+9`) | เพิ่มฟิลด์ `CreatedBy string` (`json:"createdBy"`) ใน `CustomerRecord`, map จาก `cust.CreatedByName` ใน `GetCustomers` และ `CreateCustomer`, และส่ง `userID` จาก `c.Locals("userID")` เข้า `CreateForWorkspace` |
| `internal/delivery/http/handler/workspace_handler.go` | Modified (`+69/-25`) | เพิ่ม `CreatedBy string` (`json:"createdBy"`) ใน `OrderRecord` และ `InvoiceRecord`, map จาก `CreatedByName` ใน `GetOrders`, `CreateSalesOrder`, `GetSalesOrderByID`, `GetInvoices`, `CreateInvoiceFromSO`, `GetInvoiceByID`, ส่ง `userID` ตอนสร้าง SO และ Invoice จาก SO, และแก้ UTF-8 mojibake (`â€”` → `—`, `â€“` → `–`) |

### 2.6 Delivery Layer — DTOs & Tests (`internal/delivery/http/dto/`)
| ไฟล์ | สถานะ | รายละเอียด |
| :--- | :--- | :--- |
| `internal/delivery/http/dto/customer_dto.go` | Modified (`+4`) | เพิ่ม `CreatedBy *uint` (`json:"createdBy,omitempty"`) และ `CreatedByName string` (`json:"createdByName,omitempty"`) ใน `CustomerResponse` |
| `internal/delivery/http/dto/invoice_dto.go` | Modified (`+4`) | เพิ่ม `CreatedBy *uint` (`json:"created_by,omitempty"`) และ `CreatedByName string` (`json:"created_by_name,omitempty"`) ใน `InvoiceResponse` |
| `internal/delivery/http/dto/salesreturn_dto.go` | Modified (`+4/-1`) | เปลี่ยน `CreatedBy` จาก `string` เป็น `*uint` และเพิ่ม `CreatedByName string` (`json:"created_by_name"`) ใน `SalesReturnResponse` |
| `internal/delivery/http/dto/contract_test.go` | Modified (`+4/-1`) | อัปเดต `TestSalesReturnResponseMatchesDomainJSON` ให้ส่ง `CreatedBy: &createdByID` (`uint(7)`) และ `CreatedByName: "staff"` |

---

## 3. รูปแบบการไหลของข้อมูล (Data Flow)

```text
HTTP Request (JWT Auth Middleware sets c.Locals("userID"))
  → Handler (ดึง userID เป็น *uint)
  → Usecase (บันทึก CreatedBy ลง Entity + reload FindByID เพื่อเติม CreatedByName)
  → Repository (ดึงข้อมูล + LEFT JOIN users เพื่อ map ชื่อผู้สร้าง)
  → DTO / Workspace Record (ส่งออก created_by / created_by_name หรือ createdBy)
```

---

## 4. ข้อสังเกตและจุดที่ควรตรวจสอบเพิ่มเติม

1. **`CreateForWorkspace` ใน `internal/usecase/customer/workspace.go`:**
   - มีการบันทึก `CreatedBy: in.CreatedBy` ลงฐานข้อมูลแล้ว แต่ยังไม่ได้ reload `FindByID` หลังสร้าง ทำให้ค่า `CreatedByName` ใน response ของ `POST` (สร้างลูกค้าผ่าน workspace) จะเป็นค่าว่าง `""` แตกต่างจาก `customerUsecase.Create`, `orderUsecase.Create`, และ `invoiceUsecase.CreateFromOrder`
2. **โค้ดซ้ำใน `internal/repository/postgres/order_repository.go`:**
   - `populateCreatedByNames` เขียน SQL `LEFT JOIN users` แยกไว้เอง แทนที่จะ reuse ฟังก์ชันกลาง `fetchCreatorNamesByRowID(r.getDB(ctx), ctx, "orders", ids)` จาก `creator_lookup.go`
3. **การเปลี่ยนแปลง API Contract ของ Sales Return:**
   - `SalesReturnResponse.created_by` เปลี่ยนชนิดจาก `string` เป็น `*uint` (breaking change หาก client เดิมคาดหวังเป็น string) และเพิ่มฟิลด์ `created_by_name` สำหรับแสดงชื่อแทน
4. **การจัดการ error ใน `cmd/api/main.go`:**
   - Pre-migration สำหรับ `sales_returns.created_by` ใช้ `_ = db.Exec(...).Error` (ละเว้น error) หากจำเป็นต้องตรวจสอบปัญหาใน production ควร log หรือ handle error ให้ชัดเจน
