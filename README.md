<p align="center"><img src="static/logo.png" width="110" alt="MERQAB"></p>

<h1 align="center">مِرْقاب – MERQAB</h1>

<p align="center">منصة الرصد الإعلامي الذكي · Smart media monitoring</p>

<div dir="rtl">

برنامج مخصص للصحفيين وغرف الأخبار والراصدين والباحثين. صمّم فكرته الصحفي **أحمد شلبي** هديةً لجميع زملاء المهنة.

## ماذا يفعل؟

- **رصد المواقع الإخبارية** بخمس طبقات تعمل معًا: اكتشاف RSS تلقائيًا، خريطة الموقع (Sitemap)، واجهة بيانات ووردبريس، قراءة صفحات الموقع، ومراقبة تغيّر الصفحة.
- **رصد الحسابات** على فيسبوك وX وإنستغرام وتيك توك ويوتيوب وتيليجرام، إضافةً إلى بحث Google News — بكتابة اسم المستخدم أو الرابط فقط، دون أي API.
- **التعرّف التلقائي** على اسم كل مصدر وصورته.
- **ملفات رصد بالكلمات المفتاحية** مع كلمات مستبعدة، وكلمات خاصة بكل مصدر، ومطابقة ذكية للعربية تتجاهل الهمزات والتشكيل والتاء المربوطة.
- **تصنيفات للمصادر** وفرز وفلترة حسب المصدر والمنصة واليوم.
- **تقارير PDF** منسقة وقابلة للتخصيص، وتصدير Excel.
- **واجهة عربية وإنجليزية**، ووضع فاتح وداكن.
- **خصوصية كاملة:** كل البيانات على جهازك فقط — راجع [سياسة الخصوصية](PRIVACY.md).

## التحميل

من صفحة [الإصدارات](../../releases/latest):

| الملف | الاستخدام |
|---|---|
| `Merqab-Setup-x.y.z.exe` | المثبّت (عربي / إنجليزي) |
| `Merqab-Portable-x.y.z.exe` | نسخة محمولة بدون تثبيت |
| `Merqab-x.y.z-x64.msix` | حزمة متجر مايكروسوفت |

يعمل على ويندوز 10 و11 (64 بت).

</div>

## English

Merqab is a Windows desktop program for journalists, newsrooms, media monitors and researchers. It watches news websites (RSS, sitemaps, WordPress API, page scraping, change monitoring) and public accounts on Facebook, X, Instagram, TikTok, YouTube, Telegram and Google News — no APIs needed — and shows the items that match your keyword watch lists, sorted by source and day, with PDF reports and Excel export. All data stays on your computer.

## البناء · Building

```bash
./build.sh        # -> dist/Merqab.exe  +  dist/Merqab-Setup.exe
```

يحتاج Go 1.24 و `llvm-rc` / `llvm-cvtres`. المكتبات موجودة في مجلد `vendor`.
Needs Go 1.24 and `llvm-rc` / `llvm-cvtres` (`apt install llvm`). Dependencies are vendored.

حزمة المتجر (على ويندوز مع Windows SDK) · Store package (Windows + Windows SDK):

```powershell
./packaging/msix/build-msix.ps1 -Exe dist/Merqab.exe -Version (Get-Content VERSION) `
  -IdentityName "<from Partner Center>" -Publisher "CN=<from Partner Center>" `
  -PublisherDisplayName "Ahmed Shalabi" -DisplayName "مِرْقاب – MERQAB" -Test
```

كل دفعة إلى GitHub تُبنى وتُختبر تلقائيًا، ودفع وسم مثل `v2.2.6` ينشر إصدارًا كاملًا.
Every push is built and tested by GitHub Actions; pushing a tag such as `v2.2.6` publishes a release.

## البنية · Layout

| الملف | الوظيفة |
|---|---|
| `main.go` / `window_windows.go` | تشغيل البرنامج ونافذة WebView2 |
| `store.go` | حفظ البيانات (`%APPDATA%\Merqab`) |
| `fetch.go` / `sites.go` | جلب الصفحات وطبقات رصد المواقع |
| `collect.go` | اكتشاف المصادر والجدولة والمطابقة |
| `browser.go` / `engines.go` / `embedded_windows.go` / `extract.go` | متصفح الرصد للمنصات الاجتماعية |
| `api.go` / `pdf.go` | الواجهة الداخلية والتقارير |
| `static/` | واجهة البرنامج وصفحة التقرير |
| `installer/` | المثبّت ثنائي اللغة |
| `packaging/msix/` | حزمة متجر مايكروسوفت |

## الترخيص · License

[MIT](LICENSE) © 2026 Ahmed Shalabi
