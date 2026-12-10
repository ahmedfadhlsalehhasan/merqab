package main

// يُنفَّذ داخل صفحة فيسبوك / X لاستخراج المنشورات
const extractJS = `
(async () => {
  const sleep = ms => new Promise(r => setTimeout(r, ms));
  const host = location.hostname;
  const out = {name: '', avatar: '', items: [], login: false};
  const abs = h => { try { return new URL(h, location.href).href } catch(e) { return '' } };
  const meta = p => (document.querySelector('meta[property="' + p + '"]')||{}).content || '';

  // ── X بدون تسجيل دخول: صفحة الخط الزمني العامة (المستخدمة في التضمين) ──
  if (host.includes('syndication.twitter.com') || host.includes('syndication.x.com')) {
    const nd = document.getElementById('__NEXT_DATA__');
    if (!nd) { out.blocked = true; return JSON.stringify(out); }
    let data = {}; try { data = JSON.parse(nd.textContent); } catch (e) { return JSON.stringify(out); }
    const tweets = [];
    const walk = o => {
      if (!o || typeof o !== 'object') return;
      if (Array.isArray(o)) { o.forEach(walk); return; }
      if (o.id_str && (o.full_text || o.text) && o.created_at && o.user) { tweets.push(o); return; }
      Object.values(o).forEach(walk);
    };
    walk(data);
    const seen = new Set();
    for (const t0 of tweets) {
      const rt = !!t0.retweeted_status;
      const t = t0.retweeted_status || t0;
      if (seen.has(t0.id_str)) continue; seen.add(t0.id_str);
      let text = (t.full_text || t.text || '');
      ((t.entities || {}).urls || []).forEach(u => { if (u.url && u.expanded_url) text = text.split(u.url).join(u.expanded_url); });
      const media = ((t.extended_entities || t.entities || {}).media || []);
      media.forEach(m => { if (m.url) text = text.split(m.url).join(''); });
      const user = t0.user || {};
      if (!out.name && user.name) { out.name = user.name; out.avatar = (user.profile_image_url_https || '').replace('_normal.', '_400x400.'); }
      const sn = (t.user || user).screen_name || user.screen_name || '';
      const link = t0.permalink ? 'https://x.com' + t0.permalink : 'https://x.com/' + (user.screen_name || 'i') + '/status/' + t0.id_str;
      out.items.push({text: (rt ? '🔁 @' + sn + ': ' : '') + text.trim(), link, image: media[0] ? (media[0].media_url_https || '') : '',
        published: new Date(t0.created_at).toISOString(), guid: link});
    }
    out.items = out.items.slice(0, 40);
    return JSON.stringify(out);
  }

  // انتظار ظهور المنشورات (حتى 15 ثانية) لأن المنصات تحمّلها بعد فتح الصفحة
  const ready = () => host.includes('facebook.com') ? document.querySelector('div[role="article"], div[aria-posinset]')
    : (host.includes('x.com') || host.includes('twitter.com')) ? document.querySelector('article a[href*="/status/"]')
    : document.querySelector('a[href*="/p/"], a[href*="/reel/"], a[href*="/video/"]');
  if (!host.includes('tiktok.com')) { for (let i = 0; i < 30 && !ready(); i++) await sleep(500); }
  else {
    // تيك توك يعرض كثيرًا «حدث خطأ ما — تحديث» بدل الفيديوهات لغير المسجلين، والضغط على «تحديث» يجلبها
    const tErr = () => /حدث خطأ ما|Something went wrong|يرجى معاودة المحاولة|Please try again/i.test(document.body.innerText);
    for (let k = 0; k < 5 && !ready(); k++) {
      for (let i = 0; i < 24 && !ready() && !tErr(); i++) await sleep(500);
      if (ready()) break;
      const btn = [...document.querySelectorAll('button, [role="button"], div, span')].reverse()
        .find(b => b.children.length <= 2 && /^(Refresh|تحديث|إعادة المحاولة|Try again|Retry)$/i.test((b.innerText || '').trim()));
      if (btn) btn.click(); else window.scrollBy(0, 600);
      for (let i = 0; i < 20 && !ready(); i++) await sleep(500);
    }
  }
  const isT = host.includes('tiktok.com');
  const cleanT = s => { s = (s || '').trim().replace(/^تم إنشاء\s*/, '');
    const b = s.lastIndexOf('بواسطة'); if (b > 0 && s.indexOf('باستخدام', b) > b) s = s.slice(0, b);
    s = s.replace(/\s*created by\s+.+?\s+with\s+.+$/i, ''); return s.trim(); };
  const collectT = () => {
    try { const d = JSON.parse(document.getElementById('__UNIVERSAL_DATA_FOR_REHYDRATION__').textContent);
      const u = (((d.__DEFAULT_SCOPE__ || {})['webapp.user-detail'] || {}).userInfo || {}).user || {};
      if (u.nickname) out.name = u.nickname; if (u.avatarLarger) out.avatar = u.avatarLarger; } catch (e) {}
    if (!out.name) out.name = (meta('og:title') || '').split('(@')[0].split('|')[0].trim();
    if (!out.avatar) out.avatar = meta('og:image');
    const prof = (location.pathname.split('/')[1] || '').replace('@', '').toLowerCase();
    for (const a of document.querySelectorAll('a[href*="/video/"]')) {
      const m = (a.getAttribute('href') || '').match(/\/@([^/]+)\/video\/(\d+)/); if (!m) continue;
      const img = a.querySelector('img');
      const src = img && img.src && !img.src.startsWith('data:') ? img.src : ((a.querySelector('picture source') || {}).srcset || '').split(' ')[0];
      let ts = ''; try { ts = new Date(Number(BigInt(m[2]) >> 32n) * 1000).toISOString(); } catch (e) {}
      const link = 'https://www.tiktok.com/@' + m[1] + '/video/' + m[2];
      out.items.push({text: (prof && m[1].toLowerCase() !== prof ? '🔁 @' + m[1] + ': ' : '') + cleanT(img && img.alt), link, image: src, published: ts, guid: link});
    }
    out.login = false; // حسابات تيك توك العامة لا تحتاج تسجيل دخول
  };
  const isX = host.includes('x.com') || host.includes('twitter.com');
  const collectX = () => {
    // يدعم واجهة X الجديدة (2026) والقديمة (data-testid)
    const prof = (location.pathname.split('/')[1] || '').toLowerCase();
    out.login = !!document.querySelector('a[href="/login"], a[href="/i/flow/login"], a[href*="mode=login"]')
                && !document.querySelector('article a[href*="/status/"]');
    out.name = (document.title.split(' (@')[0] || '').trim();
    const un = document.querySelector('[data-testid="UserName"]');
    if (un) out.name = un.innerText.split('\n')[0];
    const av = document.querySelector('img[src*="profile_images"]');
    out.avatar = av ? av.src.replace(/_(normal|bigger|x96|200x200)\./, '_400x400.') : '';
    const arts = [...document.querySelectorAll('article')].filter(a => !a.parentElement.closest('article'));
    for (const a of arts) {
      const own = e => e.closest('article') === a;
      const hrefs = [...a.querySelectorAll('a[href*="/status/"]')].filter(own).map(x => (x.getAttribute('href') || '').split('?')[0])
        .map(h => h.replace(/^https?:\/\/(x|twitter)\.com/, '')).filter(h => /^\/[^/]+\/status\/\d+$/.test(h));
      const h = hrefs[0]; if (!h) continue;
      const id = h.split('/').pop(), author = h.split('/')[1];
      let te = [...a.querySelectorAll('[data-testid="tweetText"]')].filter(own)[0];
      let text = te ? te.innerText.trim() : '';
      if (!text) {
        const c = [...a.querySelectorAll('div,span')].filter(own)
          .filter(e => /text-primary/.test(e.className) && /font-normal/.test(e.className) && /(whitespace-pre|line-clamp)/.test(e.className))
          .map(e => e.innerText.trim()).filter(t => t && !/^@\S+$/.test(t)).sort((x, y) => y.length - x.length);
        text = c[0] || '';
      }
      const img = [...a.querySelectorAll('img')].filter(own).find(i => /pbs\.twimg\.com\/(media|amplify_video_thumb|ext_tw_video_thumb|tweet_video_thumb)/.test(i.src));
      let ts = '';
      try { ts = new Date(Number(BigInt(id) >> 22n) + 1288834974657).toISOString(); } catch (e) {}
      const tm = [...a.querySelectorAll('time')].filter(own)[0];
      if (tm && tm.getAttribute('datetime')) ts = tm.getAttribute('datetime');
      if (!text && !img) continue;
      if (prof && author.toLowerCase() !== prof) text = '🔁 @' + author + ': ' + text;
      out.items.push({text, link: 'https://x.com' + h, image: img ? img.src : '', published: ts, guid: 'https://x.com' + h});
    }
  };
  // تمرير لتحميل منشورات أكثر (في X نجمع بعد كل تمرير لأن القائمة تُفرّغ ما يخرج من الشاشة)
  if (isX) collectX(); if (isT) collectT();
  for (let i = 0; i < 4; i++) { window.scrollBy(0, 1400); await sleep(1500); if (isX) collectX(); if (isT) collectT(); }
  // توسيع "عرض المزيد"
  document.querySelectorAll('div[role="button"],span[role="button"]').forEach(b => {
    const t = (b.innerText||'').trim();
    if (t === 'عرض المزيد' || t === 'See more' || t === 'المزيد') { try { b.click() } catch(e){} }
  });
  await sleep(800);

  if (host.includes('facebook.com')) {
    out.login = !!document.querySelector('form#login_form, input[name="email"][type="text"], input[name="pass"]')
                && !document.querySelector('div[role="article"]');
    out.name = (document.querySelector('h1')||{}).innerText || meta('og:title');
    const pic = document.querySelector('svg[role="img"] image, image[preserveAspectRatio]');
    out.avatar = pic ? (pic.getAttribute('xlink:href') || pic.getAttribute('href') || '') : meta('og:image');
    const arts = [...document.querySelectorAll('div[role="article"], div[aria-posinset]')]
      .filter(a => !a.parentElement.closest('div[role="article"], div[aria-posinset]'));
    for (const a of arts) {
      let textEl = a.querySelector('[data-ad-preview="message"], [data-ad-comet-preview="message"]');
      let text = textEl ? textEl.innerText : '';
      if (!text) {
        const parts = [...a.querySelectorAll('div[dir="auto"]')].map(d => d.innerText.trim())
          .filter(t => t.length > 20);
        text = parts.sort((x, y) => y.length - x.length)[0] || '';
      }
      const links = [...a.querySelectorAll('a[href]')].map(x => x.href)
        .filter(h => /\/posts\/|story_fbid=|\/permalink\/|\/videos\/|\/reel\/|\/photos?\/|fbid=|pfbid/.test(h));
      let link = links[0] || '';
      if (link) {
        const u = new URL(link); const keep = new URLSearchParams();
        ['story_fbid','id','fbid','v','set'].forEach(k => { if (u.searchParams.get(k)) keep.set(k, u.searchParams.get(k)) });
        link = u.origin + u.pathname + (keep.toString() ? '?' + keep : '');
      }
      const img = [...a.querySelectorAll('img')].find(i => (i.naturalWidth||i.width) > 180 && /scontent|fbcdn/.test(i.src));
      if (!text && !img) continue;
      out.items.push({text: text.trim(), link, image: img ? img.src : '',
                      guid: link || ('fb:' + text.trim().slice(0, 120))});
    }
  } else if (isX) {
    collectX();
  } else if (host.includes('instagram.com')) {
    out.login = !!document.querySelector('input[name="password"]');
    const user = (location.pathname.split('/')[1] || '');
    const h = document.querySelector('header h2, header h1');
    out.name = h ? h.innerText.trim() : user;
    // صورة الحساب تُرسم بالسكربت فقط (og:image فارغ في إنستغرام)
    const pic = [...document.querySelectorAll('header img, img')].find(i => /-19\//.test(i.src) || /profile picture|الشخصي/i.test(i.alt || ''));
    out.avatar = pic ? pic.src : meta('og:image');
    for (const a of document.querySelectorAll('a[href*="/p/"], a[href*="/reel/"]')) {
      const img = a.querySelector('img');
      const text = img ? (img.alt || '') : '';
      out.items.push({text, link: abs(a.getAttribute('href')), image: img ? img.src : '', guid: abs(a.getAttribute('href'))});
    }
  } else if (host.includes('tiktok.com')) {
    collectT();
  }
  const seen = new Set();
  out.items = out.items.filter(i => { if (seen.has(i.guid)) return false; seen.add(i.guid); return true; }).slice(0, 40);
  return JSON.stringify(out);
})()
`
