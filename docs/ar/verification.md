<div dir="rtl" align="right">

# التحقق

[English](../verification.md) | **العربية**

كل ادعاء أدناه جاء من أمر نُفّذ في هذا المستودع في 2026-12-02، Go 1.27.4، linux/amd64، AMD Ryzen 7 7435HS.

## البناء والفحوص الستاتيكية

```sh
gofmt -l .
go build ./...
go vet ./...
```

لا يطبع `gofmt -l .` شيئاً. ويخرج `go build ./...` و`go vet ./...` بالرمز 0.

## الاختبارات

```sh
go test -race -count=1 ./...
```

```
?   	github.com/Sifr-Dev/Lithos/client	[no test files]
?   	github.com/Sifr-Dev/Lithos/cmd/lithos	[no test files]
?   	github.com/Sifr-Dev/Lithos/cmd/lithos-bench	[no test files]
?   	github.com/Sifr-Dev/Lithos/cmd/lithosd	[no test files]
ok  	github.com/Sifr-Dev/Lithos/internal/bson	1.012s
ok  	github.com/Sifr-Dev/Lithos/internal/engine	4.400s
ok  	github.com/Sifr-Dev/Lithos/internal/storage	1.048s
ok  	github.com/Sifr-Dev/Lithos/internal/wire	1.535s
```

توجد 40 دالة اختبار. تعمل تسع وثلاثون منها عادياً في الحزم الأربع أعلاه. و`TestCrashHelper` هي الأربعون: تتجاوز عندما لا تكون عملية ابن، وتُطلقها اختبارا استعادة الانهيار.

| الملف | دوال الاختبار |
|---|---:|
| `internal/bson/bson_test.go` | 8 |
| `internal/storage/storage_test.go` | 6 |
| `internal/engine/engine_test.go` | 9 |
| `internal/engine/recovery_test.go` | 4، بما في ذلك مساعد الانهيار |
| `internal/wire/wire_test.go` | 8 |
| `internal/wire/protocol_test.go` | 5 |

الحزمتان `client` و`cmd/*` بلا ملفات اختبار. ويُجرَّب سطر الأوامر بنص البدء السريع أدناه وباختبارات العميل التي تغطي الأوامر نفسها عبر السلك.

## ما تغطيه الاختبارات

تغطي `internal/bson` دورات ترميز وفك ترميز، والإدخال المقتطع، وترتيب أنواع BSON، وتخطيط ObjectId، وتطبيع المفاتيح الرقمية، وJSON الموسع، وتحديثات المسارات، وترويسة حجم المستند.

وتغطي `internal/storage` الإلحاق بالسجل وإعادة تشغيله، واقتطاع الذيل الممزق، وتلف CRC، ودورات اللقطات، وتنظيف الملف المؤقت عند الكتابة فوقه، وحلقة المزامنة على فاصل.

وتغطي `internal/engine` عمليات CRUD، والمعرّفات المولّدة، والمفاتيح المكررة، وكل عامل تحديث، وupsert، وfindAndModify، والفهارس المركبة والفريدة والمتناثرة، وخرج explain، ومراحل التجميع، والاستمرار بعد إعادة الفتح، ودلالات drop. وتغطي أيضاً القراء والكتّاب المتزامنين تحت كاشف التسابق.

وتغطي `internal/wire` مرمّز OP_MSG، وتسلسلات المستندات، ورايات المجموع الاختباري، والرسائل التالفة، وتوجيه الأوامر، ودفعات المؤشرات وقتلها، ورموز الأخطاء، وexplain عبر السلك، والتجميع عبر السلك، والعملاء المتزامنين.

## استعادة الانهيار

تشغّل اختبارات الانهيار ملف الاختبار كعملية ابن. يفتح الابن مجلد بيانات بـ `-sync=always`، ويدرج مستندات، ويحدّث بعضها، ويحذف بعضها، وينفّذ نقطة تحقق اختيارياً، ويكتب سجلات أكثر، ويستدعي `os.Exit(0)` دون إغلاق المحرك أو السجل.

ويعيد الأب فتح المجلد ويتحقق من:

- وجود كل مستند قبل نقطة التحقق بقيمته الصحيحة؛
- وجود كل إدراج وتحديث وحذف بعد نقطة التحقق؛
- بقاء تعريف الفهرس وإجابته عن استعلام؛
- مطابقة إحصاءات المجموعة للعدد المتوقع.

يغطي `TestCrashRecoveryAfterCheckpoint` نقطة تحقق في منتصف الحمل. ويغطي `TestCrashRecoveryWALOnly` حملاً موجوداً في السجل فقط. ويضيف اختبار تخزين منفصل سجلاً جزئياً بعد الانهيار ويتحقق من أن إعادة التشغيل تقتطعه وتحتفظ بكل سجل كامل قبله.

الأمر:

```sh
go test ./internal/engine -run 'TestCrash' -v
```

## نص البدء السريع

أُنتج النص في README بالملفات التنفيذية من `make build` في مجلد `./lithos-data` جديد. وبُدئ الخادم بـ `-sync always`. ونُفّذت الأوامر بالترتيب، ويتضمن النص خرجها الحقيقي، بما في ذلك معرّفات ObjectId المولّدة و`executionTimeMillis` المقيسة.

ثم أُوقف الخادم بـ SIGTERM، وأُعيد تشغيله على المجلد نفسه، فأعاد `lithos count app users` القيمة 2، وهذا يثبت تحميل نقطة التحقق المكتوبة عند الإغلاق في الفتح التالي.

## التكامل المستمر

يشغّل `.github/workflows/ci.yml` الأوامر `gofmt -l` و`go vet` و`go build` و`go test -race` واختبار دخان قصير لقياس الأداء عند كل دفع إلى `main` وعند كل طلب سحب.

</div>
