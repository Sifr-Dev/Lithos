<div dir="rtl" align="right">

<p align="center"><img src="assets/brand/product.svg" alt="Lithos" width="64" height="64"></p>

# Lithos

[![CI](https://github.com/Sifr-Dev/Lithos/actions/workflows/ci.yml/badge.svg)](https://github.com/Sifr-Dev/Lithos/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.24%2B-00ADD8)
![Version](https://img.shields.io/badge/version-0.2.1-blue)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

[English](README.md) | **العربية**

Lithos قاعدة بيانات مستندات مكتوبة بلغة Go. تخزّن مستندات BSON، وتحمي الكتابة
بسجل كتابة مسبقة (WAL) محمي بفحص CRC ولقطات دورية، وتبني فهارس مرتّبة، وتشرح
خطة كل استعلام، وتنفّذ خط أنابيب تجميع، وتستجيب لمجموعة فرعية من بروتوكول
`OP_MSG` في MongoDB.

المسار الكامل موجود داخل هذا المستودع: مُرمِّز BSON، والسجل، والاستعادة،
والفهارس، والمخطِّط، والخادم، والعميل، بلا أي وحدات Go خارجية. هي موجهة لمطوري
Go الذين يريدون قاعدة بيانات مدمجة يقرؤونها ويشغّلونها، ولمن يدرس كيف تتكامل
الكتابة المسبقة والاستعادة والفهارس المرتّبة ومخطِّط الاستعلامات. وهي ليست
MongoDB وليست جاهزة للإنتاج. لا توجد مصادقة ولا TLS، لذلك لا تعرّضها لشبكة غير
موثوقة.

## ما هي

Lithos عملية واحدة على عقدة واحدة. مجلد البيانات يحتوي مجلدًا لكل قاعدة
ومجلدًا لكل مجموعة. لكل مجموعة سجل كتابة مسبقة ولقطة checkpoint. المستندات
محفوظة بصيغة BSON داخل خريطة مع قائمة بترتيب الإدراج، وكل فهرس treap مرتّب
يُعاد بناؤه في الذاكرة عند فتح المجموعة.

الخادم يتحدث `OP_MSG` عبر TCP. يدعم الإدراج والبحث والتحديث والحذف والعدّ
والقيم المميزة والتجميع وإدارة الفهارس ودفعات المؤشرات وأوامر القوائم وشرح
الخطة. العميل Go المرفق وواجهة `lithos` يستخدمان هذا البروتوكول نفسه، ولا توجد
واجهة ثانية.

## البناء

يتطلب Go بإصدار 1.24 أو أحدث.

```sh
git clone https://github.com/Sifr-Dev/Lithos.git
cd Lithos
make build
```

الأمر ينتج ثلاثة برامج: `bin/lithosd` للخادم، و`bin/lithos` لواجهة سطر
الأوامر، و`bin/lithos-bench` لقياس الأداء. البرامج الجاهزة مرفقة في صفحة
GitHub Releases، والبناء من المصدر أعلاه هو المرجع.

## البدء السريع

شغّل الخادم في طرفية أولى. مجلد البيانات يُنشأ عند أول استخدام.

```console
$ ./bin/lithosd -dir ./lithos-data -addr 127.0.0.1:27017 -sync always
2026/12/02 06:34:57 listening on 127.0.0.1:27017, data ./lithos-data, sync always
```

في طرفية ثانية، أدرج مستندين، ثم استعلم عنهما، وأنشئ فهرسًا، واقرأ الخطة:

```console
$ ./bin/lithos ping
{"ok":1}

$ ./bin/lithos insert app users '{"name":"ada","age":36}'
{"n":1,"insertedId":{"$oid":"6b0f9ff9d8ba1316bf000002"}}

$ ./bin/lithos insert app users '{"name":"grace","age":45}'
{"n":1,"insertedId":{"$oid":"6b0f9ff9beaea316bf000002"}}

$ ./bin/lithos find app users '{"age":{"$gte":30}}' -sort '{"age":1}'
{"_id":{"$oid":"6b0f9ff9d8ba1316bf000002"},"name":"ada","age":36}
{"_id":{"$oid":"6b0f9ff9beaea316bf000002"},"name":"grace","age":45}

$ ./bin/lithos createindex app users age_1 '{"age":1}'
{"createdIndex":"age_1"}

$ ./bin/lithos explain app users '{"age":36}'
{
  "explainVersion": "lithos-1",
  "namespace": "app.users",
  "queryPlanner": {
    "winningPlan": {
      "stage": "IXSCAN",
      "indexName": "age_1",
      "keyPattern": {
        "age": 1
      },
      "direction": "forward",
      "indexBounds": {
        "age": [
          "[36, 36]"
        ]
      }
    },
    "rejectedPlans": [
      {
        "stage": "IXSCAN",
        "indexName": "_id_",
        "reason": "no usable equality or range constraint on the leading field"
      },
      {
        "stage": "COLLSCAN",
        "reason": "index age_1 estimates 1 examined keys vs 2 documents"
      }
    ]
  },
  "executionStats": {
    "nReturned": 1,
    "keysExamined": 1,
    "docsExamined": 1,
    "executionTimeMillis": 0.013
  },
  "ok": 1
}

$ ./bin/lithos aggregate app users '[{"$group":{"_id":null,"n":{"$count":1},"avg":{"$avg":"$age"}}}]'
{"_id":null,"n":2,"avg":40.5}
```

أوقف الخادم بـ Ctrl-C أو بـ SIGTERM. يكتب لقطة checkpoint ويغلق WAL. أعد تشغيله
على المجلد نفسه وستجد المستندات كما هي:

```console
$ ./bin/lithos count app users
{"n":2}
```

مخرجات `explain` تسمّي الفهرس الفائز، والخطط المرفوضة وأسباب رفضها، والعمل الذي
نفّذه الاستعلام. قيمتا `keysExamined` و`docsExamined` تساويان 1 لأن فهرس
`age_1` أشار إلى مستند واحد فقط.

على القرص:

```text
lithos-data/
  app/
    users/
      data.wal     عمليات append-only منذ آخر checkpoint
      data.snap    آخر checkpoint مع المستندات وتعريفات الفهارس
```

العنوان الافتراضي `127.0.0.1:27017`. ضع `-addr host:port` قبل الأمر لاستخدام
خادم آخر: `lithos -addr 127.0.0.1:27018 ping`.

## ما تفعله

- مُرمِّز BSON مع مستندات مرتّبة وObjectId وUTC datetime وbinary وregex
  والأنواع الرقمية وextended JSON.
- سجل كتابة مسبقة بتأطير الطول وCRC32C وLSN، وسياسات `always` و`interval`
  و`never` لـ fsync، وكشف الذيل الممزق، وإلحاق دفعات بعملية fsync واحدة.
- لقطات checkpoint ذرّية: ملف مؤقت ثم fsync ثم rename ثم fsync للمجلد، مع
  checksum وعلامة LSN تتجاوزها الاستعادة.
- فهارس أحادية ومركّبة مرتّبة، وفهارس فريدة ومتناثرة، وفهرس `_id` فريد.
  تعريفات الفهارس تبقى بعد إعادة التشغيل، والمدخلات تُعاد من المستندات عند
  الفتح.
- مخطِّط استعلامات يبني حدود مساواة ونطاق، ويقدّر الحجم بعدّ البادئة الدقيق،
  ويختار أقل تقدير، ويستخدم الفهرس للترتيب عند تطابق الاتجاه، ويتوقف مبكرًا
  عند وجود limit، ويعرض الخطط المرفوضة.
- مرشحات وإسقاط وترتيب وskip وlimit؛ وعوامل تحديث `$set` و`$unset` و`$inc`
  و`$push` و`$pull`؛ وupsert و`findAndModify`.
- تجميع بمراحل `$match` و`$project` و`$sort` و`$limit` و`$skip` و`$group`
  و`$unwind` و`$count` و`$addFields`، مع `$sum` و`$avg` و`$min` و`$max`
  و`$first` و`$last` و`$push` و`$addToSet`.
- خادم `OP_MSG` مع مؤشرات وإدارة فهارس ومجموعات وexplain وbuildInfo
  وserverStatus، وعميل Go وواجهة سطر أوامر.
- استعادة بعد الانهيار مثبتة بعملية ابن تكتب وتنفّذ checkpoint ثم تكتب مرة
  أخرى وتخرج دون إغلاق.

## ما لا تفعله

- **عقدة واحدة فقط.** لا نسخ متماثل ولا failover ولا sharding ولا معاملة
  موزّعة. عملية `lithosd` واحدة تملك مجلد بيانات واحدًا.
- **لا SQL.** سطح الاستعلام هو لغة مرشحات المستندات وعوامل التحديث وخط أنابيب
  التجميع. لا يوجد محلل SQL ولا joins ولا لغة استعلام خارج ذلك.
- **ليست للإنتاج.** لا مصادقة ولا TLS ولا مستخدمون ولا أدوار ولا تحكم في
  الوصول. الخادم TCP نصّي ويثق بكل عميل.
- **لا معاملات ولا جلسات.** الذرّية لكل مستند. لا معاملات متعددة المستندات ولا
  كتابات قابلة لإعادة المحاولة ولا read concern ولا write concern.
- **مجموعة فرعية من MongoDB.** ليست كل أنواع BSON ولا كل أنواع الفهارس ولا كل
  مراحل التجميع ولا كل عوامل التحديث ولا كل أوامر السلك موجودة. مشغلات MongoDB
  الرسمية لم تُختبر معها.

القائمة الكاملة في [docs/limits.md](docs/limits.md).

## التوثيق

- [البنية](docs/architecture.md): مسار الكتابة، وWAL، واللقطات، والاستعادة،
  والفهارس، والمخطِّط، وبروتوكول السلك، والتزامن.
- [التحقق](docs/verification.md): أوامر البناء والاختبار، وجرد الاختبارات،
  واختبارات الانهيار، وإثبات البدء السريع.
- [القياسات](docs/benchmarks.md): معدلات النقل والزمن على هذا الجهاز مع أوامر
  إعادة القياس.
- [القيود](docs/limits.md): النشر، والمعاملات، والفهارس، والاستعلام، والمؤشرات،
  والتجميع، وBSON، وأسماء النطاقات، والمتانة، والبروتوكول.
- [النسخ العربية](docs/ar/architecture.md): الوثائق الأربع نفسها بالعربية.
- [سجل التغييرات](CHANGELOG.md): ما تغيّر في كل إصدار.

## التحقق

```sh
go build ./...
go vet ./...
go test -race -count=1 ./...
```

`go build` و`go vet` نظيفان. ينجح `go test -race` في `internal/bson`
و`internal/storage` و`internal/engine` و`internal/wire`. يوجد 40 دالة اختبار:
39 تعمل عادةً، وواحدة مساعدة للانهيار تعمل كعملية ابن.

<p align="center"><picture><source media="(prefers-color-scheme: light)" srcset="assets/brand/lockup-horizontal-light.svg"><img src="assets/brand/lockup-horizontal-dark.svg" alt="Sifr" width="240"></picture><br><sub><a href="https://sifr.is-a.dev/p/lithos/">Lithos</a> · part of <a href="https://sifr.is-a.dev">Sifr</a> · <a href="assets/brand/README.md">Brand assets</a></sub></p>

## الترخيص

MIT. راجع [LICENSE](LICENSE).

</div>
