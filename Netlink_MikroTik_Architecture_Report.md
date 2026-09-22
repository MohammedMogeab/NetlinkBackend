# تقرير Architecture مشروع Netlink -- MikroTik / FreeRADIUS

**الحالة:** Architecture + Implementation Report\
**التاريخ:** 20 سبتمبر 2026\
**المشروع:** Netlink / MikroTik\
**الهدف:** منصة مركزية لإدارة وبيع وتشغيل كروت الإنترنت عبر عدة شبكات
MikroTik، مع FreeRADIUS مركزي وقاعدة بيانات MariaDB مركزية.

------------------------------------------------------------------------

## 1. الهدف العام للمشروع

المشروع ليس مجرد HotSpot على MikroTik واحد. الهدف النهائي هو بناء منصة
مركزية تستطيع إدارة عدد كبير من الراوترات ونقاط بيع الإنترنت، بحيث
يستطيع العميل شراء Voucher من Netlink واستخدامه على الشبكات المسموح بها،
بينما تتم إدارة المصادقة والباقات والاستهلاك والصلاحية من النظام
المركزي.

``` text
                         ┌──────────────────────────┐
                         │       Netlink App        │
                         │   Android / Web / API    │
                         └────────────┬─────────────┘
                                      │
                                      ▼
                         ┌──────────────────────────┐
                         │     Netlink Backend      │
                         │ Users / Cards / Sales    │
                         │ Packages / Routers       │
                         └────────────┬─────────────┘
                                      │
                                      ▼
                         ┌──────────────────────────┐
                         │      MariaDB / radius    │
                         └────────────┬─────────────┘
                                      │
                                      ▼
                         ┌──────────────────────────┐
                         │       FreeRADIUS         │
                         │ Authentication           │
                         │ Authorization            │
                         │ Accounting               │
                         └────────────┬─────────────┘
                                      │
                                  WireGuard
                                      │
               ┌──────────────────────┼──────────────────────┐
               │                      │                      │
               ▼                      ▼                      ▼
        ┌─────────────┐        ┌─────────────┐       ┌─────────────┐
        │  Router 1   │        │  Router 2   │       │  Router 3   │
        │  MikroTik   │        │  MikroTik   │       │  MikroTik   │
        └──────┬──────┘        └──────┬──────┘       └──────┬──────┘
               │                      │                      │
             HotSpot                HotSpot                HotSpot
               │                      │                      │
               ▼                      ▼                      ▼
            Customers              Customers              Customers
```

العمل المنجز فعليًا حتى الآن يتركز في طبقة MikroTik + WireGuard +
FreeRADIUS + MariaDB وسياسات الباقات.

------------------------------------------------------------------------

## 2. طبقات الـArchitecture

يمكن تقسيم المشروع إلى سبع طبقات رئيسية:

1.  Client / HotSpot Layer
2.  MikroTik Routing & HotSpot Layer
3.  WireGuard Private Network
4.  Central RADIUS Layer
5.  Authentication & Policy Layer
6.  Accounting & Session Layer
7.  MariaDB Business/Data Layer

------------------------------------------------------------------------

## 3. MikroTik HotSpot Architecture

كل Router يشغل MikroTik RouterOS ويقدم HotSpot للعملاء.

مثال Router 3 الحالي:

``` text
HotSpot Profile: hsprof1
HotSpot Gateway: 192.168.1.1
DNS Name: m.com
```

الإعدادات التي تم التأكد منها:

``` text
install-hotspot-queue=yes
split-user-domain=yes
use-radius=yes
radius-accounting=yes
radius-interim-update=1m
nas-port-type=wireless-802.11
```

الدخول المطلوب بدون Cookie:

``` text
http-chap,http-pap
```

------------------------------------------------------------------------

## 4. Domain-Based RADIUS Routing

نستخدم suffix في Username لتحديد جهة المصادقة:

``` text
xxxxx@main
xxxxx@r2
xxxxx@free
```

مثال:

``` text
test500@free
```

مع:

``` text
split-user-domain=yes
```

يقوم MikroTik بفصلها إلى:

``` text
User   = test500
Domain = free
```

والـRADIUS Entry الخاص بالسيرفر المركزي:

``` text
service=hotspot
domain=free
address=10.77.0.1
```

التدفق:

``` text
test500@free
       │
       ▼
MikroTik HotSpot
       │
       ▼
split-user-domain
       │
       ├──── User = test500
       └──── Domain = free
                    │
                    ▼
            RADIUS domain=free
                    │
                    ▼
                FreeRADIUS
```

وقد تم إثبات ذلك فعليًا في Debug:

``` text
User-Name = "test2gb"
MS-CHAP-Domain = "free"
Mikrotik-Realm = "free"
NAS-IP-Address = 10.77.0.5
```

------------------------------------------------------------------------

## 5. ملاحظة عن `/radius/domain`

على RouterOS المستخدم في البيئة الحالية لا يوجد مسار منفصل:

``` text
/radius/domain
```

بل `domain` خاصية داخل RADIUS entry نفسه:

``` text
service=hotspot
domain="free"
address=10.77.0.1
src-address=10.77.0.5
```

------------------------------------------------------------------------

## 6. WireGuard Architecture

RADIUS لا يتم إرساله مباشرة عبر الإنترنت العام. تم إنشاء شبكة WireGuard
خاصة بين MikroTik routers والسيرفر المركزي.

``` text
                   Internet
                      │
                      │ UDP 51821
                      ▼
              ┌────────────────┐
              │ Hetzner Server │
              │   WireGuard    │
              │   10.77.0.1    │
              └───────┬────────┘
                      │
             Private VPN Network
                      │
       ┌──────────────┼──────────────┐
       │              │              │
       ▼              ▼              ▼
 Router 1         Router 2        Router 3
 10.77.0.3        10.77.0.4       10.77.0.5
```

Public endpoint:

``` text
2.29.43.166:51821
```

RADIUS داخل النفق:

``` text
10.77.0.1:1812
10.77.0.1:1813
```

------------------------------------------------------------------------

## 7. عناوين الراوترات

``` text
Hetzner / FreeRADIUS: 10.77.0.1
Router 1:             10.77.0.3
Router 2:             10.77.0.4
Router 3:             10.77.0.5
```

Router 2 تم اختبار WireGuard عليه بنجاح، وRouter 3 أثبت الاتصال فعليًا
بوصول Access-Request من `10.77.0.5` إلى `10.77.0.1:1812`.

> ملاحظة: ظهر في تاريخ المختبر استخدام سابق لـ`10.77.0.5` لPeer أقدم.
> قبل Production يجب التأكد من عدم وجود Peer قديم يحمل نفس `AllowedIPs`.

------------------------------------------------------------------------

## 8. WireGuard Addressing Strategy

للراوترات الجديدة تم اختيار `/32`:

``` text
Router 3: 10.77.0.5/32
```

وعلى السيرفر:

``` text
AllowedIPs = 10.77.0.5/32
```

كل Router يمثل Peer مستقلًا.

------------------------------------------------------------------------

## 9. RADIUS Network Architecture

``` text
Customer
   │
   ▼
MikroTik HotSpot
   │
   │ Access-Request
   ▼
RADIUS Entry
domain=free
   │
   ▼
WireGuard
   │
   ▼
10.77.0.1:1812
   │
   ▼
FreeRADIUS
   │
   ▼
MariaDB
```

والرد يعود كـ`Access-Accept` أو `Access-Reject`.

------------------------------------------------------------------------

## 10. RADIUS Ports

``` text
UDP 1812 = Authentication
UDP 1813 = Accounting
127.0.0.1:18120 = FreeRADIUS inner-tunnel
```

تم التحقق من listeners:

``` text
127.0.0.1:18120
10.77.0.1:1812
0.0.0.0:1813
[::]:1812
[::]:1813
```

------------------------------------------------------------------------

## 11. FreeRADIUS Clients

كل MikroTik Router معروف لدى FreeRADIUS كـclient مستقل:

``` text
Router1 → 10.77.0.3
Router2 → 10.77.0.4
Router3 → 10.77.0.5
```

مع RADIUS Shared Secret لا يتم تضمينه في التقرير.

تم تفعيل:

``` text
require_message_authenticator = true
```

------------------------------------------------------------------------

## 12. Router Identification

Router 3 أرسل:

``` text
NAS-Identifier = "R3"
NAS-IP-Address = 10.77.0.5
```

وهذا يسمح مستقبلًا بربط الجلسات والمبيعات والتقارير بالراوتر أو الموقع.

------------------------------------------------------------------------

## 13. MariaDB Architecture

قاعدة البيانات:

``` text
MariaDB
Database: radius
```

الجداول المهمة:

``` text
packages
cards
radcheck
radreply
radusergroup
radacct
radpostauth
card_session_locks
```

------------------------------------------------------------------------

## 14. جدول packages

``` text
packages
├── id
├── name
├── price_yer
├── data_limit_bytes
├── time_limit_seconds
├── validity_seconds
├── upload_bps
├── download_bps
├── is_active
└── created_at
```

هناك ثلاثة أنواع منفصلة من الحدود:

-   `data_limit_bytes`: كمية البيانات.
-   `time_limit_seconds`: وقت الاتصال التراكمي.
-   `validity_seconds`: مدة الصلاحية منذ أول تفعيل.

`Time Limit` ليس هو `Validity`.

------------------------------------------------------------------------

## 15. الباقة الشهرية الجديدة

تم إنشاء Package ID `7`:

``` text
Name: Monthly Unlimited 3M
Price: 10,000 YER
Data: 0
Time: 2,592,000 seconds (30 days)
Validity: 2,592,000 seconds (30 days)
Upload: 2 Mbps
Download: 3 Mbps
```

لكن دعم `data_limit_bytes = 0` كمعنى لـUnlimited **لم يتم تفعيله بعد**.
المنطق الحالي يعتبر صفرًا = لا توجد بيانات متبقية، ولذلك هذه النقطة
Pending.

------------------------------------------------------------------------

## 16. Cards Architecture

جدول `cards`:

``` text
id
username
package_id
status
expire_reason
activated_at
expires_at
created_at
```

الحالات:

``` text
unused
active
expired
disabled
```

أسباب الانتهاء:

``` text
data
time
validity
```

------------------------------------------------------------------------

## 17. Card Lifecycle

``` text
             Card Created
                  │
                  ▼
               unused
                  │
                  │ First successful Access-Accept
                  ▼
               active
                  │
       ┌──────────┼───────────┐
       │          │           │
       ▼          ▼           ▼
    Data End   Time End   Validity End
       │          │           │
       └──────────┼───────────┘
                  ▼
               expired
```

ويمكن إداريًا تحويل الكرت إلى `disabled`.

------------------------------------------------------------------------

## 18. First-Use Activation

Trigger:

``` text
activate_card_after_accept
```

بعد `INSERT` إلى `radpostauth`، إذا كان:

``` text
NEW.reply = 'Access-Accept'
```

يتم:

``` text
status = active
activated_at = NOW()
expires_at = NOW() + package.validity_seconds
```

فقط عندما يكون الكرت `unused`.

الصلاحية تبدأ عند أول Authentication ناجح، وليس عند إنشاء الكرت.

------------------------------------------------------------------------

## 19. Authentication Architecture

عند دخول:

``` text
test500@free
```

يصل إلى FreeRADIUS:

``` text
User-Name = test500
Mikrotik-Realm = free
```

ثم يتم التحقق من `radcheck` ومن جدول `cards` وسياسات الباقة.

------------------------------------------------------------------------

## 20. Card Status Enforcement

في اختبار `test2gb` تم العثور على:

``` text
status = expired
```

فتم تنفيذ `reject` وإرسال `Access-Reject`. هذا أثبت أن Card Status
Policy تعمل فعليًا.

------------------------------------------------------------------------

## 21. اختبار Router 3 الحقيقي

وصل Access-Request:

``` text
From: 10.77.0.5
To:   10.77.0.1:1812
```

وتضمن:

``` text
User-Name = "test2gb"
MS-CHAP-Domain = "free"
Mikrotik-Realm = "free"
NAS-Identifier = "R3"
NAS-IP-Address = 10.77.0.5
Framed-IP-Address = 192.168.1.9
Message-Authenticator = present
```

هذا أثبت:

``` text
HotSpot             ✅
Domain splitting    ✅
RADIUS routing      ✅
WireGuard           ✅
Router3 client      ✅
RADIUS secret       ✅
Message Auth        ✅
FreeRADIUS          ✅
MariaDB             ✅
SQL lookup          ✅
Card status policy  ✅
Access-Reject       ✅
```

------------------------------------------------------------------------

## 22. Package Enforcement

FreeRADIUS يحمل من قاعدة البيانات:

``` text
Remaining Data
Remaining Usage Time
Remaining Validity
Rate Limit
```

------------------------------------------------------------------------

## 23. Remaining Data

الحساب الحالي:

``` text
Package Data Limit
-
SUM(acctinputoctets + acctoutputoctets)
=
Remaining Data
```

إذا كان `Remaining Data <= 0`:

``` text
status = expired
expire_reason = data
Access-Reject
```

------------------------------------------------------------------------

## 24. Remaining Usage Time

``` text
Package Time Limit
-
SUM(acctsessiontime)
=
Remaining Usage Time
```

إذا وصل للصفر:

``` text
status = expired
expire_reason = time
```

------------------------------------------------------------------------

## 25. Remaining Validity

قبل التفعيل يتم استخدام `package.validity_seconds`.

بعد التفعيل:

``` text
expires_at - NOW()
```

وعند انتهاء الصلاحية:

``` text
status = expired
expire_reason = validity
```

------------------------------------------------------------------------

## 26. Session Timeout

يتم حساب:

``` text
Session-Timeout =
MIN(Remaining Usage Time, Remaining Validity)
```

ثم يرسل FreeRADIUS القيمة إلى MikroTik.

------------------------------------------------------------------------

## 27. Speed Enforcement

الباقة تحتوي:

``` text
upload_bps
download_bps
```

ويتم تحويلها إلى:

``` text
Mikrotik-Rate-Limit
```

مثل:

``` text
2M/4M
```

أو:

``` text
2M/3M
```

وMikroTik يستخدم `install-hotspot-queue=yes`.

------------------------------------------------------------------------

## 28. Data Quota Enforcement على MikroTik

للباقات المحدودة يتم إرسال:

``` text
Mikrotik-Total-Limit
```

بقيمة البيانات المتبقية.

أما الباقات Unlimited فتحتاج تعديلًا لاحقًا بحيث لا يتم إرسال
`Mikrotik-Total-Limit = 0`.

------------------------------------------------------------------------

## 29. Accounting Architecture

``` text
Access-Accept
      │
      ▼
User connects
      │
      ▼
Accounting-Start
      │
      ▼
radacct
      │
      ▼
Interim-Update every 1 minute
      │
      ▼
Update usage
      │
      ▼
Accounting-Stop
```

HotSpot:

``` text
radius-accounting=yes
radius-interim-update=1m
```

------------------------------------------------------------------------

## 30. radacct

`radacct` هو المصدر الأساسي لحساب الاستهلاك التراكمي، ويحتوي على معلومات
الجلسات مثل الوقت والرفع والتنزيل وNAS وClient IP وغيرها.

------------------------------------------------------------------------

## 31. Simultaneous Session Protection

تم استخدام:

``` text
Simultaneous-Use := 1
```

بهدف منع Voucher واحد من العمل في أكثر من جلسة في الوقت نفسه.

------------------------------------------------------------------------

## 32. Session Lock Architecture

يوجد جدول:

``` text
card_session_locks
```

مع Triggers:

``` text
card_lock_after_radacct_start
card_lock_after_radacct_update
```

لتحديث الجلسة النشطة وحذف الـlock عند انتهاء الجلسة.

------------------------------------------------------------------------

## 33. radpostauth

يتم استخدام `radpostauth` لتسجيل نتائج:

``` text
Access-Accept
Access-Reject
```

كما يعتمد Trigger تفعيل الكرت على `Access-Accept`.

------------------------------------------------------------------------

## 34. Password Privacy

تم تعديل تسجيل `radpostauth` بحيث لا يتم تخزين كلمة مرور المستخدم:

``` text
pass = ''
```

وهذا أفضل أمنيًا.

------------------------------------------------------------------------

## 35. Automatic Card Status Refresh

يوجد Stored Procedure:

``` text
refresh_card_status(p_username)
```

لتحديث حالة الكرت بناءً على البيانات والوقت والصلاحية. MariaDB Event
Scheduler غير مفعل حاليًا باختيار المشروع.

------------------------------------------------------------------------

## 36. FreeRADIUS Debug Architecture

للتشخيص:

``` bash
sudo freeradius -X
```

لا يمكن تشغيل FreeRADIUS كخدمة systemd و`freeradius -X` معًا على نفس
المنافذ، وإلا يظهر:

``` text
Address already in use
```

------------------------------------------------------------------------

## 37. حالة Debug الحالية

تم العثور على عملية:

``` text
PID 292658
freeradius -X
```

وكانت تستمع على:

``` text
127.0.0.1:18120
10.77.0.1:1812
0.0.0.0:1813
```

بينما `freeradius.service` كان متوقفًا.

------------------------------------------------------------------------

## 38. Backup Configuration Lesson

لا يجب وضع ملفات Backup داخل:

``` text
/etc/freeradius/3.0/sites-enabled/
```

لأن FreeRADIUS قد يقرأها كVirtual Server إضافي، كما حدث مع:

``` text
Duplicate virtual server "default"
```

المكان المناسب:

``` text
/etc/freeradius/3.0/backups/
```

------------------------------------------------------------------------

## 39. Security Architecture

RADIUS غير مكشوف مباشرة على الإنترنت العام.

``` text
MikroTik
   │
WireGuard encrypted tunnel
   │
10.77.0.1
   │
FreeRADIUS
```

------------------------------------------------------------------------

## 40. Message-Authenticator

تم تفعيل:

``` text
require_message_authenticator = true
```

والطلبات الفعلية من MikroTik تحتوي `Message-Authenticator`.

------------------------------------------------------------------------

## 41. Secrets Architecture

الأسرار الرئيسية:

``` text
WireGuard Private Keys
RADIUS Shared Secret
MariaDB Credentials
Voucher Passwords
```

لا يجب hard-code هذه القيم في التقارير أو Source Code أو Logs. كما يجب
تدوير RADIUS Shared Secret الذي سبق كشفه قبل Production.

------------------------------------------------------------------------

## 42. Application Architecture المستقبلية

``` text
Mobile App
       │
       ▼
Backend API
       │
       ├── Create Voucher
       ├── Sell Voucher
       ├── List Packages
       ├── Card Status
       ├── Usage
       ├── Active Sessions
       ├── Routers
       └── Reports
              │
              ▼
            MariaDB
              │
              ▼
          FreeRADIUS
              │
              ▼
           MikroTik
```

تطبيق Android لا ينبغي أن يتصل مباشرة بـMikroTik أو MariaDB.

------------------------------------------------------------------------

## 43. Business Layer المقترحة

``` text
Operators
   │
   ├── Sites
   │     └── Routers
   ├── Packages
   ├── Cards / Vouchers
   ├── Customers
   ├── Sales
   ├── Sessions
   └── Reports
```

------------------------------------------------------------------------

## 44. دورة شراء واستخدام Voucher مستقبلًا

``` text
Customer
   │
   ▼
Netlink App
   │
   ▼
Backend
   │
   ├── Validate payment
   ├── Select package
   ├── Generate voucher
   └── Store card
          │
          ▼
       MariaDB
          │
          ▼
Customer receives username/password
          │
          ▼
Connect to participating Wi-Fi
          │
          ▼
MikroTik HotSpot
          │
          ▼
FreeRADIUS
          │
          ▼
Check voucher/package
          │
     ┌────┴────┐
     │         │
   Accept    Reject
     │
     ▼
Internet Access
```

------------------------------------------------------------------------

## 45. Authentication Decision Engine

``` text
Does user exist?
        │
Is password correct?
        │
Does card exist?
        │
Is package active?
        │
Card disabled?
        │
Card expired?
        │
Data remaining?
        │
Usage time remaining?
        │
Validity remaining?
        │
Already active elsewhere?
        │
        ▼
      ACCEPT
```

عند القبول يمكن إرسال:

``` text
Rate Limit
Session Timeout
Remaining Data Limit
```

------------------------------------------------------------------------

## 46. Authentication مقابل Accounting

``` text
Authentication / 1812:
هل يسمح لهذا المستخدم بالدخول الآن؟

Accounting / 1813:
ماذا استهلك المستخدم بعد دخوله؟
```

------------------------------------------------------------------------

## 47. ما تم إثباته فعليًا

``` text
Client
  ↓
Router 3 HotSpot
  ↓
test2gb@free
  ↓
split-user-domain
  ↓
WireGuard
  ↓
10.77.0.1:1812
  ↓
FreeRADIUS
  ↓
MariaDB
  ↓
Find user/password/card
  ↓
status = expired
  ↓
Access-Reject
  ↓
Router 3
```

إذن أجزاء كبيرة من Core Architecture تعمل فعليًا وليست مجرد تصميم نظري.

------------------------------------------------------------------------

## 48. ما يزال غير مكتمل

### Unlimited packages

حاليًا:

``` text
data_limit_bytes = 0
```

يؤدي إلى:

``` text
remaining data = 0
```

ويجب لاحقًا تعديل المنطق إلى:

``` text
data_limit_bytes = 0
        ↓
Unlimited
        ↓
Do NOT enforce data expiration
        ↓
Do NOT send Mikrotik-Total-Limit
```

هذا التعديل تم تأجيله.

------------------------------------------------------------------------

## 49. SQL Connection Pool

ظهرت رسالة:

``` text
Need more connections to reach 10 spares
```

ثم تم فتح Connection إضافية بنجاح. لم تكن سبب فشل Authentication، لكنها
تحتاج Performance Tuning قبل Production.

------------------------------------------------------------------------

## 50. Database Privileges

قبل Production يجب تقليل صلاحيات مستخدم MariaDB الخاص بـFreeRADIUS إلى
أقل صلاحيات لازمة، ومراجعة Definers الخاصة بالـprocedures والـtriggers.

------------------------------------------------------------------------

## 51. Accounting Production Tests المطلوبة

نحتاج Test Matrix كاملًا يشمل:

``` text
Login
Logout
Interim Update
Forced Disconnect
Router reboot
Server reboot
Tunnel disconnect
Stale session
Same card from second device
Data exhaustion
Time exhaustion
Validity expiration
Disabled card
Inactive package
```

خصوصًا حالات Concurrency وRace Conditions.

------------------------------------------------------------------------

## 52. البنية النهائية المستهدفة

``` text
                         NETLINK PLATFORM
┌─────────────────────────────────────────────────────────────────┐
│                   Android / Web / Dashboard                     │
│                              │                                  │
│                              ▼                                  │
│                        Backend API                              │
│                              │                                  │
│          ┌───────────────────┼──────────────────┐               │
│          │                   │                  │               │
│          ▼                   ▼                  ▼               │
│       Customers          Packages            Sales              │
│       Vouchers           Pricing             Reports            │
│          │                   │                  │               │
│          └───────────────────┼──────────────────┘               │
│                              ▼                                  │
│                           MariaDB                               │
│                              ▲                                  │
│                              │                                  │
│                        FreeRADIUS                               │
│                   Auth + Policy + Accounting                    │
│                              │                                  │
└──────────────────────────────┼──────────────────────────────────┘
                               │
                         10.77.0.1
                               │
                     WireGuard Private VPN
                               │
            ┌──────────────────┼───────────────────┐
            │                  │                   │
            ▼                  ▼                   ▼
       10.77.0.3          10.77.0.4          10.77.0.5
        Router 1           Router 2            Router 3
            │                  │                   │
          HotSpot            HotSpot             HotSpot
            │                  │                   │
            ▼                  ▼                   ▼
         Clients            Clients             Clients
```

------------------------------------------------------------------------

## 53. مسؤولية كل Component

  Component              المسؤولية
  ---------------------- ---------------------------------------------------
  MikroTik               HotSpot، Network Access، Queues، RADIUS Client
  WireGuard              شبكة خاصة مشفرة بين الراوترات والسيرفر
  FreeRADIUS             Authentication، Authorization، Policy، Accounting
  MariaDB                Users، Cards، Packages، Sessions، Usage
  `radcheck`             Authentication Credentials
  `cards`                دورة حياة Voucher
  `packages`             السعر والسرعة والحدود والصلاحية
  `radacct`              الاستهلاك والجلسات
  `radpostauth`          نتيجة محاولات الدخول
  `card_session_locks`   إدارة وحماية الجلسات المتزامنة
  Backend                Business Logic وAPI
  Android App            واجهة العميل
  Dashboard              الإدارة والمبيعات والتقارير

------------------------------------------------------------------------

## 54. الحالة الحالية للمشروع

``` text
MikroTik HotSpot               Implemented
WireGuard                      Implemented
Multi-router connectivity      Implemented
Central FreeRADIUS             Implemented
MariaDB integration            Implemented
RADIUS domain routing          Implemented
Card authentication            Implemented
Card status enforcement        Implemented
First-login activation         Implemented
Validity enforcement           Implemented
Time quota logic               Implemented
Data quota logic               Implemented for limited packages
Speed policy                   Implemented in RADIUS policy
Accounting                     Implemented
Interim updates                Configured
Session locking                Implemented
Password log privacy           Implemented
Unlimited data                 Pending
Full concurrency hardening     Needs further production testing
SQL privilege hardening        Pending
SQL pool tuning                Pending
Secret rotation                Pending
Backend API                    Future layer
Android integration            Future layer
Admin Dashboard                Future layer
Payment integration            Future layer
```

------------------------------------------------------------------------

## 55. القرار المعماري الأساسي

مركز النظام ليس:

``` text
App → MikroTik
```

بل:

``` text
                MariaDB
                   ▲
                   │
App → Backend → Business Logic
                   │
                   ▼
               FreeRADIUS
                   │
               WireGuard
                   │
                MikroTik
```

بهذا يصبح MikroTik هو **Network Enforcement Point**، بينما تبقى السياسات
والبيانات والـVouchers مركزية.

هذا يسمح بإضافة Router 4 أو Router 50 أو Router 500 مستقبلًا دون إعادة
تصميم المنصة بالكامل.

------------------------------------------------------------------------

## 56. الخلاصة

الـCore الحالي للمشروع مبني على فصل واضح بين:

-   MikroTik لتنفيذ الوصول والسياسات الشبكية.
-   WireGuard لتأمين الاتصال بين الفروع والسيرفر.
-   FreeRADIUS لاتخاذ قرارات Authentication/Authorization وإدارة
    Accounting.
-   MariaDB كمصدر مركزي للباقات والكروت والجلسات والاستهلاك.
-   Backend/Application Layer مستقبلية لإدارة المبيعات والعملاء والدفع
    والـVouchers.

تم اختبار المسار الفعلي من Router 3 إلى FreeRADIUS وقاعدة البيانات
بنجاح، بما في ذلك Domain Routing والتحقق من الكرت وإرجاع Access-Reject
الصحيح للكرت المنتهي.

أهم الأعمال المتبقية قبل Production هي دعم Unlimited بصورة صحيحة،
اختبارات Accounting/Concurrency الشاملة، Hardening لصلاحيات قاعدة
البيانات، SQL Pool Tuning، تدوير الأسرار، ثم بناء Backend API والتطبيق
ولوحة الإدارة.
