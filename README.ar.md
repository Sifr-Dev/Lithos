<div dir="rtl" align="right">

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

```text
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
make build
make race
make run
make help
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

```text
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