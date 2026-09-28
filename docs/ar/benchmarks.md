<div dir="rtl" align="right">

# قياسات الأداء

[English](../benchmarks.md) | **العربية**

قيس في 2025-11-12 على الجهاز الذي يبني هذا المستودع:

- AMD Ryzen 7 7435HS، 16 معالجاً منطقياً
- ذاكرة 15 GiB، Linux، XFS على LVM
- Go 1.27.4، linux/amd64
- مجلد البيانات على XFS، فكلفة `fsync` حقيقية
- 20,000 مستند، وحمولة 120 بايتاً، وفهرس على `k`
- حجم الدفعة 500، وعميل متزامن واحد عبر TCP على الواجهة المحلية
- المحرك والخادم والعميل في عملية واحدة؛ وكل عملية مقيسة رحلة OP_MSG كاملة مع استنزاف المؤشر

التقارير الخام: [results-always.md](../../benchmarks/results-always.md)،
[results-interval.md](../../benchmarks/results-interval.md)،
[results.json](../../benchmarks/results.json)،
[results-interval.json](../../benchmarks/results-interval.json)،
[go-bench.txt](../../benchmarks/go-bench.txt).

## `-sync=always`

كل كتابة مُقَرَّة نُفّذ عليها fsync.

| حمل العمل | العمليات | المدة | المعدل | p50 | p95 |
|---|---:|---:|---:|---:|---:|
| insertMany، 500 لكل دفعة | 20,000 مستند | 0.235 s | 84,928 مستند/ث | - | - |
| مساواة مفهرسة (`k = value`) | 300 | - | - | 24 µs | 46 µs |
| نطاق مفهرس، ترتيب، حد 10 | 300 | - | - | 38 µs | 76 µs |
| مسح مجموعة، `payload =` غير مفهرس | 100 | - | - | 3.37 ms | 5.12 ms |
| updateOne (زيادة `$inc` بـ `_id`) | 2,000 | 3.705 s | 540 عملية/ث | - | - |
| deleteOne (بـ `_id`) | 2,000 | 3.523 s | 568 عملية/ث | - | - |
| تجميع (`$match` + `$group`) | 20 | - | - | 3.88 ms | 5.24 ms |

المستندات بعد حمل الحذف: 18,000. ومجلد البيانات: 4.5 MiB.

## `-sync=interval`

يُنفّذ fsync على السجل كل 100 ms.

| حمل العمل | العمليات | المدة | المعدل | p50 | p95 |
|---|---:|---:|---:|---:|---:|
| insertMany، 500 لكل دفعة | 20,000 مستند | 0.151 s | 132,730 مستند/ث | - | - |
| مساواة مفهرسة | 300 | - | - | 24 µs | 44 µs |
| نطاق مفهرس، ترتيب، حد 10 | 300 | - | - | 38 µs | 79 µs |
| مسح مجموعة | 100 | - | - | 4.30 ms | 6.35 ms |
| updateOne | 2,000 | 0.076 s | 26,165 عملية/ث | - | - |
| deleteOne | 2,000 | 0.065 s | 30,624 عملية/ث | - | - |
| تجميع | 20 | - | - | 4.93 ms | 8.37 ms |

## قياسات Go الدقيقة

داخل العملية، `-sync=never`، و1000 تكرار لكل قياس، و20,000 مستند حيث يحتاج القياس مجموعة:

```
BenchmarkInsertOne-16              1000    9443 ns/op
BenchmarkFindIndexedEquality-16    1000    2632 ns/op
BenchmarkFindCollectionScan-16     1000 2434528 ns/op
BenchmarkUpdateOne-16              1000   10668 ns/op
BenchmarkAggregate-16              1000 3076543 ns/op
BenchmarkEncode-16                 1000   188.9 ns/op
```

## إعادة القياس

```sh
make build
./bin/lithos-bench -docs 20000 -queries 300 -updates 2000 -deletes 2000 \
  -sync always -out benchmarks/results-always.md -json-out benchmarks/results.json
./bin/lithos-bench -docs 20000 -queries 300 -updates 2000 -deletes 2000 \
  -sync interval -out benchmarks/results-interval.md -json-out benchmarks/results-interval.json
make bench-go > benchmarks/go-bench.txt
```

ينشئ `lithos-bench` مجلداً جديداً تحت `.bench-data/` لكل تشغيل. ولا يعيد استخدام تشغيلات سابقة ولا يحذفها.

## ماذا تعني هذه الأرقام

بحث المساواة المفهرس نزول واحد في treap وجلب مستند واحد. واستعلام النطاق ينزل إلى حد أدنى، ويمر على 100 مفتاح بالترتيب، ويطبّق المرشّح ويتوقف بعد 10 مستندات معادة لأن الفهرس يوفّر الترتيب. ومسح المجموعة يقرأ كل مستند، ولهذا ينمو خطياً مع حجم المجموعة.

معدلا التحديث والحذف مع `-sync=always` يحكمهما fsync واحد لكل عملية، لا بنية البيانات. ويعرض وضع الفاصل العملية نفسها دون ذلك الـ fsync.

مجموعة البيانات وكل الفهارس تتسع في ذاكرة الصفحات. هذا ليس قياس أداء محدوداً بالقرص ولا متزامناً ولا متعدد العقد. وكاتب واحد نشط في كل مرة لأن الكتابات تأخذ قفل المجموعة. وإنتاجية الإدراج تستثني إنشاء الفهارس.

المضيف مشترك، فالمعدلات المطلقة تتحرك بين التشغيلات. ويبقى نطاق زمن الاستجابة المفهرس والفجوة بين البحث المفهرس ومسح المجموعة مستقرين.

</div>
