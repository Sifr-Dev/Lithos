<img src="assets/negative-mark.svg" alt="Negative" width="64" />

# Lithos

قاعدة بيانات مستندات مكتوبة بلغة Go، مع مُرمِّز BSON داخل المستودع، وسجل كتابة
مسبق (WAL) محمي بـ CRC، ولقطات checkpoint، وفهارس مرتّبة، ومخطِّط استعلامات قابل
للتفسير (explain)، وتجميع (aggregation)، ومجموعة فرعية صغيرة من بروتوكول
`OP_MSG` في MongoDB.

[![CI](https://github.com/Sifr-Dev/Lithos/actions/workflows/ci.yml/badge.svg)](https://github.com/Sifr-Dev/Lithos/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.24%2B-00ADD8)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

**اللغات:** [English](README.md) | العربية

Negative — SIFR Engineering Renaissance

## ما هو Lithos

Lithos قاعدة بيانات مستندات تعمل ضمن عملية واحدة (single process). المستندات
بصيغة BSON وتُخزَّن في ملفات لكل قاعدة بيانات/مجموعة، ويضمن متانتها سجل كتابة
مسبق append-only بإطارات CRC32C ولقطات checkpoint. يتحدث الخادم مجموعة فرعية
محدودة عمدًا من بروتوكول `OP_MSG` في MongoDB، لذلك يستطيع العميل Go المرفق
وأدوات بسيطة على شكل أدوات Mongo من الإدراج والاستعلام والفهرسة والتجميع عبر
TCP.

هذا المشروع دراسة هندسية في المتانة وتخطيط الاستعلامات، وليس بديلًا عن MongoDB.
مصفوفة الميزات أدناه هي القائمة المرجعية لما يعمل فعلًا.

## القدرات الحالية

كل بند في هذه القائمة له اختبار أو أمر داخل هذا المستودع.

- **مُرمِّز BSON منفذ داخل المستودع** (`internal/bson`): مستندات مرتّبة،
  doubles، strings، documents، arrays، binary، ObjectId، bool، UTC datetime،
  null، regex، int32/int64، timestamp، MinKey/MaxKey؛ ترميز وفك ترميز، ونسخ
  عميق، والبحث بالمسار، وترتيب أنواع MongoDB ومفاتيح الخرائط القانونية.
  الاختبارات: `internal/bson/bson_test.go`.
- **ObjectId بطول 12 بايت** يتضمن طابعًا زمنيًا بأربعة بايتات وقيمة للعملية
  وعدّادًا (`bson.NewObjectID`، `TestObjectID`).
- **متانة WAL** (`internal/storage`): إطار يتكون من الطول + CRC32C + LSN،
  وسياسات `fsync` (`always`, `interval`, `never`)، وكشف الذيل الممزق (torn tail)
  واقتطاعه، وإلحاق دفعات بعملية `fsync` واحدة. الاختبارات:
  `TestWALAppendReplay`، `TestWALReplayTruncatesTornTail`،
  `TestWALDetectsCorruptCRCTail`.
- **لقطات checkpoint**: ملف مؤقت + `fsync` + `rename` ذرّي، مع checksum وعلامة
  LSN، والاستعادة تتجاوز سجلات WAL التي تغطيها اللقطة. الاختبارات:
  `TestSnapshotRoundTrip`، `TestSnapshotOverwriteLeavesNoTemp`.
- **إثبات الاستعادة بعد الانهيار داخل عملية ابن**: كتابات وتحديثات وحذف، ثم
  checkpoint في المنتصف، ثم كتابات إضافية، ثم `os.Exit(0)` دون إغلاق؛ وبعد
  إعادة الفتح يُتحقق من كل تغيير قبل اللقطة وبعدها. اختبار منفصل يضيف سجل WAL
  ممزقًا بعد الانهيار ويتحقق من الاقتطاع وإعادة التشغيل.
  الأوامر: `go test ./internal/engine -run 'TestCrash' -v`.
- **CRUD**: `insertOne`/`insertMany` (مرتّب وغير مرتّب)، ومرشحات تدعم
  `$eq,$ne,$gt,$gte,$lt,$lte,$in,$nin,$and,$or,$nor,$exists,$regex,$options,
  $not,$size,$all,$elemMatch,$type`؛ وإسقاط (projection) وترتيب (sort) و
  skip/limit؛ و`updateOne/Many` مع `$set,$unset,$inc,$push,$pull`؛ وحذف واحد أو
  متعدد؛ وupsert؛ و`findAndModify`. الاختبارات: `TestCRUDBasics`،
  `TestUpdateOperators`، `TestUpsertAndFindAndModify`.
- **الفهارس**: فهرس `_id` فريد، وفهارس أحادية الحقل ومركبة وفريدة ومتناثرة
  (sparse) في بنية treap مرتّبة؛ تُصان عند كل إدراج/تحديث/حذف؛ وتُحفظ تعريفاتها
  في اللقطات وفي WAL، وتُعاد بناء المدخلات عند الفتح. الاختبارات:
  `TestUniqueAndSparseIndexes`، `TestIndexesAndExplain`، `TestPersistenceReopen`.
- **مخطِّط استعلامات مع مخرجات explain**: حدود مساواة على البادئة وحدود نطاق،
  وتقدير الانتقائية بعدّ البادئة الدقيق، وتخطيط بادئة مركبة، وترتيب مغطّى
  بالفهرس، وتوقف مبكر واعٍ بالـ limit، وأسباب رفض الخطط، و
  `keysExamined`/`docsExamined`/`nReturned`/`executionTimeMillis`.
  الاختبارات: `TestIndexesAndExplain`؛ CLI: `lithos explain ...`.
- **التجميع (aggregation)**: `$match` (تُدفع المرحلة الأولى إلى مخطِّط
  الاستعلامات)، `$project`، `$sort`، `$limit`، `$skip`، و`$group` مع `$sum`،
  `$avg`، `$min`، `$max`، `$count` (امتداد Lithos)، إضافةً إلى `$first`،
  `$last`، `$push`، `$addToSet`، `$unwind`، `$count`، `$addFields`/`$set`.
  الاختبارات: `TestAggregation`.
- **مجموعة فرعية من بروتوكول السلك**: `OP_MSG` (2013)، قسم الجسم (body section)
  وتسلسلات المستندات من النوع 1 (kind-1)، والتحقق الاختياري من checksum الوارد،
  ومعرّفات الطلب/الرد. الأوامر: `hello`/`isMaster`، `ping`، `insert`، `find`،
  `update`، `delete`، `createIndexes`، `listIndexes`، `dropIndexes`، `drop`،
  `dropDatabase`، `aggregate`، `count`، `distinct`، `findAndModify`، `create`،
  `listCollections`، `listDatabases`، `getMore`، `killCursors`، `explain`،
  `buildInfo`، `serverStatus`، `endSessions`. المؤشرات (cursors) تعيد
  `firstBatch`/`nextBatch`، وتُغلق عند الاستنفاد، وتُبلّغ بالرمز 43 للمعرّفات
  المجهولة. الاختبارات: `internal/wire/wire_test.go`،
  `internal/wire/protocol_test.go`.
- **عميل Go** (`client`): اتصال، ودوال مساعدة مصنّفة لـ CRUD والفهارس
  والتجميع، وأخطاء أوامر بأكواد MongoDB، واستنفاد المؤشرات.
- **التزامن**: `RWMutex` لكل مجموعة، ومستندات مخزّنة غير قابلة للتغيير، وقارئات
  وكاتبون متزامنون، و`go test -race ./...` نظيف. الاختبارات:
  `TestConcurrentReadersWriters`، `TestConcurrentClients`.
- **إيقاف لطيف**: checkpoint + إغلاق WAL عند SIGINT/SIGTERM في `lithosd`.

### مصفوفة التوافق مع MongoDB

| المجال | الحالة | التفصيل |
|---|---|---|
| أنواع BSON الأساسية | مجموعة فرعية | لا Decimal128 ولا Code/CodeWScope ولا DBPointer ولا Symbol |
| ObjectId | نعم | 12 بايت، hex/extended JSON |
| OP_MSG | مجموعة فرعية | أقسام الجسم وتسلسل المستندات؛ الردود تستخدم الجسم فقط |
| OP_QUERY / OP_COMPRESSED | لا | مرفوضة |
| hello / ping | نعم | حقول مصافحة خادم مستقل (standalone) |
| insert/find/update/delete | نعم | الأوامر المذكورة أعلاه |
| Cursors / getMore / killCursors | نعم | دفعات مادية بالكامل على الخادم |
| الفهارس | مجموعة فرعية | أحادي، مركّب، فريد، متناثر، `_id` |
| فهارس المصفوفات متعددة المفاتيح (multikey) | لا | المصفوفات تُفهرَس كقيم كاملة |
| فهارس text / geo / hashed / TTL / wildcard / partial | لا | — |
| مخطِّط الاستعلامات | مجموعة فرعية | اختيار فهرس واحد، حدود بادئة/نطاق، ترتيب مغطّى |
| Explain | نعم | الخطة، الخطط المرفوضة، إحصاءات التنفيذ |
| مراحل التجميع | مجموعة فرعية | المراحل المذكورة أعلاه؛ لا `$lookup` ولا `$facet` ولا `$bucket` ولا `$merge`/`$out` ولا `$graphLookup` ولا دوال نوافذ |
| عوامل التحديث | مجموعة فرعية | `$set,$unset,$inc,$push,$pull`؛ لا خطوط أنابيب تحديث ولا `arrayFilters` ولا `$rename` ولا `$mul` |
| Upsert / findAndModify | نعم | الصيغ الأساسية |
| المصادقة / TLS | لا | الخادم TCP نصّي بلا مصادقة |
| الجلسات / الكتابات القابلة لإعادة المحاولة | لا | `endSessions` عملية لا أثر لها |
| المعاملات | لا | ذرّية على مستوى المستند ودفعات WAL لكل عملية فقط |
| Write concern | مُتجاهَل | كل كتابة تُقرّ محليًا؛ `w:0` ما زال يتلقى ردًا |
| Read concern / read preference | لا | — |
| النسخ المتماثل / التجزئة (sharding) | لا | عقدة واحدة وعملية واحدة |
| Change streams / oplog | لا | — |
| Collation | لا | مقارنة ثنائية فقط |
| Views / التحقق من المخطط / السلاسل الزمنية | لا | — |
| مشغلات MongoDB الرسمية | غير مُتحقَّق منها | مجموعة فرعية من البروتوكول فقط؛ مُختبَرة بالعميل Go المرفق |
| `$group: {$count: ...}` | امتداد Lithos | ليست صيغة MongoDB صحيحة؛ `$sum: 1` تعمل أيضًا |

## البدء السريع

يتطلب Go 1.24 أو أحدث. لا Docker ولا خدمات خارجية ولا وحدات Go من طرف ثالث.

```sh
make build

# Terminal 1
./bin/lithosd -dir ./lithos-data -addr 127.0.0.1:27017 -sync always

# Terminal 2
./bin/lithos ping
./bin/lithos insert app users '{"name":"ada","age":36}'
./bin/lithos insert app users '{"name":"grace","age":45}'
./bin/lithos find app users '{"age":{"$gte":30}}' -sort '{"age":1}'
./bin/lithos createindex app users age_1 '{"age":1}'
./bin/lithos explain app users '{"age":36}'
./bin/lithos aggregate app users '[{"$group":{"_id":null,"n":{"$count":1},"avg":{"$avg":"$age"}}}]'
```

يطبع CLI صيغة extended JSON، مستندًا واحدًا في كل سطر. العنوان الافتراضي
`127.0.0.1:27017`، ويمكن تغييره بـ `-addr` قبل الأمر أو بعده؛ الصيغة الموثقة هي
`lithos -addr host:port ping`.

مثال حقيقي لمخرجات explain من الأوامر أعلاه:

```json
{"explainVersion":"lithos-1","namespace":"app.users",
 "queryPlanner":{"winningPlan":{"stage":"IXSCAN","indexName":"age_1",
   "keyPattern":{"age":1},"direction":"forward","indexBounds":{"age":["[36, 36]"]}},
  "rejectedPlans":[
   {"stage":"IXSCAN","indexName":"_id_","reason":"no usable equality or range constraint on the leading field"},
   {"stage":"COLLSCAN","reason":"index age_1 estimates 1 examined keys vs 2 documents"}]},
 "executionStats":{"nReturned":1,"keysExamined":1,"docsExamined":1,"executionTimeMillis":0.02},"ok":1}
```

ترتيب الملفات على القرص:

```
lithos-data/
  app/
    users/
      data.wal     append-only CRC-framed operations
      data.snap    latest checkpoint (documents + index definitions)
```

## التنصيب والإعداد

لا توجد خطوة تنصيب نظامية: المشروع وحدة Go واحدة دون اعتماديات خارجية، ويُبنى
إلى ثلاثة برامج تنفيذية في `bin/`:

```sh
make build     # ينتج bin/lithosd و bin/lithos و bin/lithos-bench
make race      # go test -race ./...
make run       # يبني ويشغّل lithosd بالعنوان الافتراضي
make help      # قائمة الأهداف
```

| الهدف | الأمر |
|---|---|
| `make build` | `go build -o bin/lithosd ./cmd/lithosd` مع بناء `lithos` و `lithos-bench` |
| `make test` | `go test ./...` |
| `make race` | `go test -race ./...` |
| `make vet` | `go vet ./...` |
| `make fmt` | `gofmt -w` على كل ملفات `.go` |
| `make bench` | يبني ثم يشغّل `lithos-bench` ويحدّث ملفات `benchmarks/` |
| `make bench-go` | microbenchmarks على `internal/engine` و `internal/bson` |
| `make clean` | يحذف `bin/` |

## الاستخدام

### خيارات تشغيل الخادم (`lithosd`)

| العلم | القيمة الافتراضية | المعنى |
|---|---|---|
| `-dir` | `./lithos-data` | مجلد البيانات (ملفات WAL واللقطات) |
| `-addr` | `127.0.0.1:27017` | عنوان الاستماع TCP |
| `-sync` | `always` | سياسة `fsync` لـ WAL: `always` أو `interval` أو `never` |
| `-sync-interval` | `100ms` | الفاصل الزمني لـ `fsync` عند `-sync=interval` |
| `-checkpoint-bytes` | `33554432` (32 MiB) | إنشاء checkpoint عند بلوغ WAL هذا الحجم |
| `-checkpoint-ops` | `20000` | إنشاء checkpoint بعد هذا العدد من عمليات الكتابة |

مثال تشغيل متحفظ (كل كتابة تُثبَّت على القرص):

```sh
./bin/lithosd -dir /var/lib/lithos -addr 127.0.0.1:27017 -sync always
```

### أوامر CLI (`lithos`)

```
lithos [-addr host:port] <command> [args]

  ping
  insert <db> <coll> <json>
  find <db> <coll> [filter-json] [-sort json] [-projection json] [-limit n] [-skip n] [-batch n]
  count <db> <coll> [filter-json]
  update <db> <coll> <filter-json> <update-json> [-upsert] [-multi]
  delete <db> <coll> [filter-json] [-one]
  aggregate <db> <coll> <pipeline-json-array> [-batch n]
  createindex <db> <coll> <name> <key-json> [-unique] [-sparse]
  indexes <db> <coll>
  explain <db> <coll> [filter-json] [-sort json]
  drop <db> <coll>
  dropdb <db>
  dbs
  collections <db>
```

أمثلة:

```sh
./bin/lithos insert app users '{"name":"ada","age":36}'
./bin/lithos find app users '{"age":{"$gte":30}}' -sort '{"age":1}' -limit 10
./bin/lithos update app users '{"name":"ada"}' '{"$inc":{"age":1}}' -multi
./bin/lithos delete app users '{"age":{"$lt":18}}' -one
./bin/lithos createindex app users email_1 '{"email":1}' -unique -sparse
./bin/lithos indexes app users
./bin/lithos aggregate app users '[{"$group":{"_id":"$age","n":{"$count":1}}}]'
./bin/lithos dbs
./bin/lithos collections app
```

### استخدام العميل من Go

الحزمة `client` تغلّف بروتوكول `OP_MSG`. الدوال المصدَّرة: `Dial`،
`DialTimeout`، `Ping`، `InsertOne`، `InsertMany`، `Find`، `FindOne`،
`UpdateOne`، `UpdateMany`، `Upsert`، `DeleteOne`، `DeleteMany`، `Count`،
`Distinct`، `Aggregate`، `CreateIndex`، `ListIndexes`، `DropCollection`،
`DropDatabase`، `FindAndModify`، و`RunCommand` للأوامر الخام.

قيد مهم: الأنواع `bson.Doc` و`bson.Field` معرّفة في `internal/bson`، لذا لا
تستطيع وحدة Go خارجية استيراد `client` اليوم؛ الحزمة قابلة للاستخدام من داخل
هذا المستودع فقط (مثل `cmd/lithos`). الواجهة المدعومة للاستخدام الخارجي هي CLI
أو بروتوكول `OP_MSG` مباشرة.

الشكل البرمجي للعميل من داخل الوحدة:

```go
c, err := client.Dial("127.0.0.1:27017")
if err != nil { log.Fatal(err) }
defer c.Close()

id, err := c.InsertOne("app", "users", bson.D(bson.F("name", "ada"), bson.F("age", int32(36))))
if err != nil { log.Fatal(err) }

docs, err := c.Find("app", "users", client.FindOptions{
    Filter: bson.D(bson.F("age", bson.D(bson.F("$gte", int32(30))))),
    Sort:   bson.D(bson.F("age", int32(1))),
    Limit:  10,
})
```

أخطاء الأوامر تأتي على شكل `*client.CommandError` وتحمل كود MongoDB واسمه.

### مرجع أكواد الأخطاء

| الكود | الاسم | متى يظهر |
|---:|---|---|
| 1 | `InternalError` | فشل داخلي غير مصنّف |
| 2 | `BadValue` | قيمة غير صالحة في أمر أو مرشح |
| 9 | `FailedToParse` | JSON/BSON غير صالح |
| 26 | `NamespaceNotFound` | قاعدة أو مجموعة غير موجودة |
| 27 | `IndexNotFound` | فهرس غير موجود |
| 28 | `PathNotViable` | مسار غير صالح في مفتاح فهرس |
| 43 | `CursorNotFound` | معرّف مؤشر منتهٍ أو مجهول |
| 48 | `NamespaceExists` | إنشاء مجموعة موجودة |
| 59 | `CommandNotFound` | أمر غير مدعوم |
| 66 | `ImmutableField` | محاولة تعديل حقل غير قابل للتغيير مثل `_id` |
| 67 | `CannotIndexParallel` | تعريف فهرس غير صالح (مثل مصفوفة متوازية) |
| 73 | `InvalidNamespace` | اسم قاعدة/مجموعة يخالف القواعد |
| 85 | `IndexOptionsConflict` | فهرس بالاسم نفسه بخيارات مختلفة |
| 86 | `IndexKeySpecsConflict` | فهرس بالاسم نفسه بمفاتيح مختلفة |
| 96 | `OperationFailed` | فشل العملية |
| 112 | `WriteConflict` | تعارض كتابة |
| 11000 | `DuplicateKey` | خرق فهرس فريد (بما فيه `_id`) |
| 31254 | `Location31254` | خلط الإدراج والاستثناء في projection |
| 40415 | `UnknownField` | حقل غير معروف في أمر |

قواعد أسماء النطاقات أضيق من MongoDB: اسم القاعدة `[A-Za-z0-9_-]{1,64}`، واسم
المجموعة لا يبدأ بنقطة ولا يستخدم `system.` ولا يتجاوز 120 حرفًا.

## التحقق

نُفِّذت الأوامر التالية على هذه الآلة في 2026-11-29 (Go 1.27.4، Linux):

```sh
go build ./...            # نجح
go vet ./...              # نجح
gofmt -l .                # لا مخرجات
go test -race -count=1 ./...
```

النتيجة: نجحت حزم `internal/bson` و`internal/storage` و`internal/engine`
و`internal/wire`، ولا توجد ملفات اختبار في `client` و`cmd/*`. إجمالي دوال
الاختبار 40: 39 تُشغَّل، وواحدة مساعد انهيار تُتخطّى داخل العملية نفسها لأنها
تُشغَّل كعملية ابن. التوزيع حسب الملف:

| الملف | دوال الاختبار |
|---|---:|
| `internal/bson/bson_test.go` | 8 |
| `internal/storage/storage_test.go` | 6 |
| `internal/engine/engine_test.go` | 9 |
| `internal/engine/recovery_test.go` | 4 (منها مساعد انهيار بعملية ابن) |
| `internal/wire/wire_test.go` | 8 |
| `internal/wire/protocol_test.go` | 5 |

اختبارات الانهيار تُشغِّل ملف الاختبار كعملية ابن، وتكتب بـ `-sync=always`، ثم
`os.Exit(0)` دون إغلاق، ثم يعيد الأب الفتح ويتحقق من كل مستند وحذف وفهرس ومن
اقتطاع الذيل الممزق.

كما جُرِّبت دورة تشغيل حقيقية: تشغيل `lithosd` على منفذ بديل، ثم `ping`،
و`insert`، و`find`، و`createindex`، و`explain`، و`aggregate`، و`indexes`، وكلها
أعادت النتائج المتوقعة.

## البنية والتنفيذ

| المسار | الدور |
|---|---|
| `internal/bson` | أنواع BSON، مستندات مرتّبة، ترميز/فك ترميز، مقارنة، ObjectId، extended JSON |
| `internal/storage` | تأطير WAL وCRC و`fsync` وإعادة التشغيل، وملفات لقطات ذرّية |
| `internal/engine` | دورة حياة المحرك/القاعدة/المجموعة، CRUD، المرشحات، التحديثات، الفهارس، المخطِّط، التجميع |
| `internal/wire` | مُرمِّز OP_MSG، خادم TCP، توزيع الأوامر، سجل المؤشرات، أمر explain |
| `client` | عميل Go والدوال المصنّفة |
| `cmd/lithosd` | برنامج الخادم مع إيقاف لطيف |
| `cmd/lithos` | واجهة سطر الأوامر |
| `cmd/lithos-bench` | قياس أداء شامل ينتج Markdown + JSON |

**مسار الكتابة:** التحقق من الفهارس الفريدة تحت قفل الكتابة للمجموعة ← إلحاق
سجل WAL واحد أو أكثر (عملية `fsync` واحدة للدفعة مع `-sync=always`) ← تطبيق
التغيير على خريطة المستندات في الذاكرة وعلى الفهارس المرتّبة ← ربما checkpoint.
المستندات المخزّنة غير قابلة للتغيير؛ التحديثات تستبدل المؤشرات، لذا تحمل
القارئات قفل القراءة للبحث فقط ويمكنها الاحتفاظ بالمستندات بعد تحرير القفل.

**مسار الاستعلام:** استخراج قيود المساواة/النطاق من أعلى المرشح ومن فروع
`$and` ← بناء خطة حدود لكل فهرس ← التقدير بعدّ البادئة الدقيق ← اختيار أقل
تقدير (أو COLLSCAN إن لم يكن أي فهرس أفضل) ← مسح treap ← تطبيق المرشح الكامل ←
ترتيب مغطّى أو في الذاكرة ← skip/limit ← الإسقاط. ويُبلّغ explain عن الخطة
الفائزة والخطط المرفوضة معًا.

## القياسات

التقارير الكاملة: [`benchmarks/results-always.md`](benchmarks/results-always.md)،
[`benchmarks/results-interval.md`](benchmarks/results-interval.md)، وJSON الخام في
[`benchmarks/results.json`](benchmarks/results.json) و
[`benchmarks/results-interval.json`](benchmarks/results-interval.json)،
وmicrobenchmarks في [`benchmarks/go-bench.txt`](benchmarks/go-bench.txt).

العتاد: AMD Ryzen 7 7435HS، 16 معالجًا منطقيًا، 15 GiB RAM، Linux 6.x، XFS على
LVM؛ Go 1.27.4. الحمل: 20,000 مستند، حقل payload بطول 120 بايت، حجم دفعة 500،
فهرس واحد على `k`، عميل متزامن واحد عبر TCP على loopback، والمحرك والخادم داخل
العملية. مجلد البيانات 4.8 MiB. البذرة 42. `-sync=always` يعني `fsync` واحدًا
لكل دفعة كتابة (ولكل عملية عند التحديث/الحذف الأحادي).

`-sync=always` (إقرارات متينة):

| الحمل | العمليات | المعدل | p50 | p95 |
|---|---:|---:|---:|---:|
| insertMany، 500/دفعة | 20,000 مستند | 82,567 مستند/ث | — | — |
| مساواة مفهرسة (`k = value`) | 300 | — | 33 µs | 46 µs |
| نطاق مفهرس + ترتيب + حد 10 | 300 | — | 47 µs | 93 µs |
| مسح مجموعة، `payload =` غير مفهرس | 100 | — | 3.77 ms | 5.19 ms |
| updateOne (`$inc` بـ `_id`) | 2,000 | 768 عملية/ث | — | — |
| deleteOne (بـ `_id`) | 2,000 | 810 عملية/ث | — | — |
| تجميع (`$match` + `$group`) | 20 | — | 5.05 ms | 6.68 ms |

`-sync=interval` (نافذة `fsync` 100 ms):

| الحمل | العمليات | المعدل | p50 | p95 |
|---|---:|---:|---:|---:|
| insertMany، 500/دفعة | 20,000 مستند | 94,377 مستند/ث | — | — |
| مساواة مفهرسة | 300 | — | 34 µs | 61 µs |
| نطاق مفهرس + ترتيب + حد 10 | 300 | — | 48 µs | 79 µs |
| مسح مجموعة | 100 | — | 3.60 ms | 5.10 ms |
| updateOne | 2,000 | 16,967 عملية/ث | — | — |
| deleteOne | 2,000 | 21,291 عملية/ث | — | — |
| تجميع | 20 | — | 5.45 ms | 8.31 ms |

Microbenchmarks في Go (`Benchmark*`، 20,000 مستند، `sync=never`): إدراج
5.9 µs/عملية، بحث مساواة مفهرس 3.6 µs/عملية، مسح مجموعة كامل 3.51 ms/عملية،
تحديث 13.9 µs/عملية، تجميع 4.45 ms/عملية، ترميز BSON 257 ns/عملية.

المنهجية: كل استعلام رحلة `OP_MSG` كاملة تشمل استنفاد المؤشر؛ والنسب المئوية
بالرتبة الأقرب على 300 عينة (100 للمسح، و20 للتجميع). معدل الإدراج لا يشمل
إنشاء الفهرس. البيانات وكل الفهارس تتسع في الذاكرة/صفحة التخزين المؤقت؛ هذا ليس
قياسًا محدودًا بالقرص ولا متزامنًا ولا متعدد العقد. كاتب واحد نشط في وقت واحد
لأن الكتابات تأخذ قفل المجموعة. أُهملت جولات استكشافية سابقة على `/tmp`
(tmpfs)؛ الأرقام أعلاه على XFS حتى تكون كلفة `fsync` حقيقية.

## استكشاف الأخطاء

| العرض | السبب المحتمل | المعالجة |
|---|---|---|
| `connect: dial tcp ...: connect: connection refused` | `lithosd` غير مشغّل أو العنوان مختلف | شغّل الخادم وتحقق من تطابق `-addr` في الطرفين |
| `listen: listen tcp ...: bind: address already in use` | منفذ 27017 مستخدم | أوقف العملية الأخرى أو استخدم `-addr 127.0.0.1:27018` |
| `connect: ...` مع منفذ صحيح لكن لا رد | جدار ناري أو الاستماع على loopback فقط | تحقق من `-addr` وربط الشبكة |
| `DuplicateKey` (11000) | خرق فهرس فريد، بما فيه `_id` | استخدم قيمة مختلفة تطابق قيد الفهرس |
| `NamespaceNotFound` (26) | القاعدة/المجموعة لم تُنشأ بعد | أنشئها بأول `insert` (أو أمر `create` عبر البروتوكول) |
| `CursorNotFound` (43) | مؤشر استُنفد أو أُغلق بـ `killCursors` | أعد تنفيذ `find` |
| فشل استعلام `$regex` | صيغة RE2 لا تدعم lookaround أو backreferences | أعد كتابة النمط بصيغة RE2 |
| `InvalidNamespace` (73) | اسم يخالف `[A-Za-z0-9_-]{1,64}` أو يبدأ بنقطة | أعد تسمية القاعدة/المجموعة |
| بدء بطيء مع مجموعات كبيرة | الفهارس تُعاد بناؤها في الذاكرة عند الفتح | قلّل حجم المجموعات أو أبقِ العملية تعمل |
| فقدان كتابات حديثة بعد انهيار | `-sync=never` أو نافذة `interval` | استخدم `-sync=always` عند الحاجة للمتانة |
| سجل يقول إن الذيل اقتُطع | سجل WAL ممزق من انهيار أثناء الكتابة | سلوك متوقع؛ الاستعادة تتجاوز/تقتطع الجزء التالف |
| خطأ في فك ترميز BSON | نوع غير مدعوم (Decimal128، Code، Symbol...) | استخدم الأنواع المدعومة فقط |
| عمليتا `lithosd` على المجلد نفسه | لا يوجد قفل ملفات | لا تشغّل نسختين على `-dir` واحد |

تنبيه أمني: لا توجد مصادقة ولا TLS ولا صلاحيات. شغّل الخادم على loopback أو
شبكة موثوقة فقط، ولا تعرّضه لشبكة غير موثوقة.

## القيود

- **ليست متوافقة مع MongoDB.** تنفذ نموذج مستندات ومجموعة فرعية من البروتوكول،
  لا دلالات MongoDB. المشغلات غير العميل المرفق غير مُتحقَّق منها.
- لا مصادقة ولا TLS ولا مستخدمين ولا أدوار ولا تحكم في الوصول الشبكي. لا تعرّضه
  لشبكة غير موثوقة.
- لا معاملات ولا جلسات ولا كتابات قابلة لإعادة المحاولة ولا write concern ولا
  read concern ولا change streams ولا نسخ متماثل ولا تجزئة. الذرّية لكل مستند.
  التحديث/الحذف متعدد المستندات يُتحقق منه مسبقًا ويُلحق كدفعة WAL واحدة ثم
  يُطبَّق تحت قفل الكتابة؛ إذا ماتت العملية أثناء كتابة الدفعة وقبل اكتمال
  `fsync`، تحتفظ الاستعادة ببادئة السجلات السليمة وتقتطع الذيل الممزق، لذا قد
  يبقى جزء من الدفعة. القراءات غير معزولة بين المجموعات.
- الفهارس تُعاد بناؤها في الذاكرة عند الفتح. التعريفات والمستندات متينة؛ أما
  مدخلات الفهارس فلا تُخزَّن على القرص. زمن البدء ينمو مع حجم المجموعة.
- المصفوفات لا تُفهرَس متعددة المفاتيح؛ قيمة المصفوفة تُفهرَس كمفتاح واحد.
  الفهارس المتناثرة تتخطى المستندات الناقصة لأي حقل مفهرس (قاعدة MongoDB
  للمركّب المتناثر مختلفة).
- المخطِّط أحادي الفهرس وقائم على الاستدلال: لا تقاطع فهارس ولا تجربة خطط
  متعددة ولا نموذج كلفة ولا إحصاءات histogram. لا يستخدم الترتيب الفهرس إلا
  عندما يوفّر الفهرس الترتيب باتجاهات موحّدة.
- المؤشرات مادية: `find`/`aggregate` تحسب النتيجة كاملة قبل الدفعة الأولى.
  المؤشر غير مرتبط باتصال ولا ينتهي عند قطع الاتصال؛ يبقى حتى الاستنفاد أو
  القتل. لا مؤشرات tailable/exhaust.
- التجميع في الذاكرة وأحادي الخيط، بلا كتابة إلى القرص، وبلا `$lookup` أو
  `$facet` أو `$bucket` أو `$merge` أو `$out` أو `$graphLookup` أو
  `$setWindowFields` أو `$function`. و`$group: {$count: ...}` امتداد Lithos.
- دعم BSON مجموعة فرعية: لا Decimal128 ولا Code ولا DBPointer ولا Symbol.
- قواعد أسماء النطاقات أضيق من MongoDB، كما هو موضح أعلاه.
- WAL يُقتطع عند checkpoints فقط؛ مع `-sync=never` أو فاصل طويل، تفقد الانهيارات
  النافذة غير المثبّتة بحكم التعريف.
- Regex يستخدم صيغة RE2 في Go لا PCRE. التحقق من المرشح كسول: عامل مجهول أو
  regex غير صالح يُبلَّغ عنه عند فحص مستند، لذا قد تقبل مجموعة فارغة مرشحًا
  كانت MongoDB سترفضه.
- عملية واحدة فقط: لا قفل ملفات يمنع نسختي `lithosd` من فتح مجلد البيانات نفسه.
- حزمة `client` غير قابلة للاستيراد من وحدة خارجية لأنها تعتمد على
  `internal/bson`؛ استخدم CLI أو `OP_MSG` مباشرة من خارج المستودع.

## خارطة الطريق (غير منفَّذة)

هذه أعمال مستقبلية صريحة، وليست ميزات:

- المصادقة وTLS وإدارة المستخدمين والأدوار.
- معاملات متعددة المستندات وجلسات.
- فهارس multikey وpartial/TTL/text/geospatial.
- ملفات فهارس على القرص واستعادة فهارس تزايدية.
- مخطِّط قائم على الكلفة بتجربة خطط متعددة وتقاطع فهارس.
- تجميع تدفقي مع كتابة إلى القرص، و`$lookup`، و`$facet`، ومراحل نوافذ.
- مهل للمؤشرات، ومؤشرات tailable، وتنظيف مؤشرات مرتبط بالاتصال.
- نسخ متماثل، وتجزئة، وchange streams، وoplog.
- اختبار توافق مع مشغلات MongoDB الرسمية.
- `OP_QUERY`/`OP_COMPRESSED` وإصدارات السلك القديمة.

## روابط

- [README بالإنجليزية](README.md)
- [مصفوفة الميزات والقدرات](#القدرات-الحالية)
- [مرجع الأوامر والإعدادات](#الاستخدام)
- [استكشاف الأخطاء](#استكشاف-الأخطاء)
- [القياسات](#القياسات)
- [الترخيص](LICENSE)

## الترخيص

MIT. راجع [`LICENSE`](LICENSE).
