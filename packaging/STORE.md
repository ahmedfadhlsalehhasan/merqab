# رفع مِرْقاب إلى متجر مايكروسوفت

حزمة المتجر MSIX لا تحتاج شهادة توقيع، لأن مايكروسوفت توقّعها بنفسها بعد الموافقة. وبعد النشر يختفي تحذير SmartScreen لمن يثبّت من المتجر.

## 1) حجز الاسم والحصول على الهوية

1. ادخل إلى Partner Center: https://partner.microsoft.com/dashboard/apps-and-games/overview
2. **New product ← MSIX or PWA app**، واحجز الاسم (مثلًا `مِرْقاب – MERQAB`، أو `Merqab` إن رُفض الشَّكل أو الشَّرطة).
3. افتح **Product management ← Product identity** وانسخ القيم الأربع:
   - `Package/Identity/Name` → المتغير `MSIX_IDENTITY_NAME`
   - `Package/Identity/Publisher` (يبدأ بـ `CN=`) → `MSIX_PUBLISHER`
   - `Package/Properties/PublisherDisplayName` → `MSIX_PUBLISHER_DISPLAY_NAME`
   - الاسم المحجوز نفسه حرفيًا → `MSIX_DISPLAY_NAME`
4. ضعها في GitHub: **Settings ← Secrets and variables ← Actions ← Variables ← New repository variable**.
5. ادفع وسم إصدار جديد (مثل `v2.2.7`) أو شغّل **Actions ← build ← Run workflow**، وحمّل ملف `.msix` من الإصدار.

> مهم: الحزمة المبنية بالقيم الافتراضية (`AhmedShalabi.Merqab`) للتجربة فقط — المتجر يرفضها. يجب بناؤها بقيم Partner Center.

## 2) إرسال الحزمة (Submission)

| القسم | ماذا تختار |
|---|---|
| Pricing and availability | مجاني (Free)، كل الأسواق |
| Properties ← Category | Productivity (الإنتاجية) — أو News & weather |
| Properties ← Privacy policy URL | `https://github.com/ahmedfadhlsalehhasan/merqab/blob/main/PRIVACY.md` |
| Properties ← Website | `https://github.com/ahmedfadhlsalehhasan/merqab` |
| Age ratings | أجب على الاستبيان: لا محتوى عنيف أو جنسي، لا مشتريات، يعرض محتوى من الإنترنت يختاره المستخدم |
| Packages | ارفع `Merqab-x.y.z-x64.msix` |
| Store listings | العربية والإنجليزية (النصوص أدناه) + لقطات شاشة (1366×768 أو أكبر، واحدة على الأقل) |

### تبرير صلاحية runFullTrust (يُطلب في Submission options)

> Merqab is a classic Win32 desktop application (Go + WebView2) packaged with the Desktop Bridge. It needs runFullTrust to run as a desktop process, start its local interface on 127.0.0.1, and launch the user's installed Chrome/Edge browser to read public pages the user chooses to monitor.

## 3) نصوص صفحة المتجر

### العربية

**الوصف:**

مِرْقاب منصة رصد إعلامي ذكية على سطح المكتب، مخصصة للصحفيين وغرف الأخبار والراصدين والباحثين. صمّم فكرته الصحفي أحمد شلبي هديةً لجميع زملاء المهنة.

أضف المواقع الإخبارية والحسابات التي تتابعها برابطها أو اسم المستخدم فقط، وحدّد كلماتك المفتاحية، وسيعرض مِرْقاب تلقائيًا كل ما يُنشر ويطابق اهتمامك، مرتبًا حسب المصدر واليوم.

**المزايا:**
- رصد المواقع الإخبارية بخمس طبقات: RSS، خريطة الموقع، واجهة ووردبريس، قراءة الصفحات، ومراقبة التغييرات
- رصد فيسبوك وX وإنستغرام وتيك توك ويوتيوب وتيليجرام وGoogle News دون أي API
- التعرّف التلقائي على اسم المصدر وصورته
- ملفات رصد بالكلمات المفتاحية والكلمات المستبعدة، مع مطابقة ذكية للعربية
- تصنيفات للمصادر وفلترة حسب المنصة والمصدر واليوم
- تقارير PDF منسقة وقابلة للتخصيص، وتصدير Excel
- واجهة عربية وإنجليزية، ووضع فاتح وداكن
- كل بياناتك على جهازك فقط

**كلمات البحث:** رصد إعلامي، صحافة، أخبار، غرفة أخبار، كلمات مفتاحية، تقارير

### English

**Description:**

Merqab is a smart desktop media-monitoring platform built for journalists, newsrooms, media monitors and researchers. Conceived by journalist Ahmed Shalabi as a gift to colleagues in the profession.

Add the news websites and accounts you follow by link or username, set your keywords, and Merqab automatically shows everything published that matches your interests, sorted by source and day.

**Features:**
- Website monitoring with five layers: RSS, sitemaps, WordPress API, page reading and change monitoring
- Facebook, X, Instagram, TikTok, YouTube, Telegram and Google News — no APIs needed
- Automatic source name and picture detection
- Keyword watch lists with excluded words and smart Arabic matching
- Source categories and filters by platform, source and day
- Beautiful, customizable PDF reports and Excel export
- Arabic and English interface, light and dark mode
- All your data stays on your computer

**Search terms:** media monitoring, journalism, news, newsroom, keywords, reports

## 4) بعد الإرسال

تستغرق المراجعة عادة من يوم إلى ثلاثة أيام. إن رُفضت الحزمة يرسل المتجر سبب الرفض بالتفصيل في Partner Center.
