# Smart Campaign Composer — AI Developer Case Study (2026)

## İş Bağlamı
Müşterilerimize her gün milyonlarca kişiye SMS ve email gönderimi sağlıyoruz. Bir kampanya hazırlamak için hedef kitleyi tanımlamak, her kanal için metin yazmak ve karakter limitlerine uymak gerekiyor.

Bu case'te pazarlamacının yalnızca ne istediğini doğal dille yazdığı, gerisini Claude'un önerdiği ve son kararı insanın verdiği uçtan uca bir sistem geliştirmen bekleniyor.

---

## Kullanıcı Akışı

**Örnek Brief:**
> “Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.”

1. **Kitle Çıkarılır:** Claude brief'ten bir segment kuralı üretir; arayüz kaç kişiye gideceğini gösterir.
2. **Mesajlar Üretilir:** SMS ve email içeriği ekrana stream edilerek akar.
3. **İnsan Onaylar:** Pazarlamacı önizler, gerekirse düzenler ve onaylar.
4. **Gönderilir:** Mesajlar asenkron kuyruk üzerinden mock provider'a gönderilir.
5. **Canlı İzlenir:** Dashboard gönderim durumunu canlı olarak gösterir.

*Not: Gerçek kimseye mesaj gitmez. Alıcılar oluşturulacak sahte kullanıcılardır, gönderim ise yazılacak mock provider'a yapılır.*

---

## Fonksiyonel Gereksinimler

### Kitle (Audience)
- Claude'un ürettiği segment kuralı backend'de doğrulanır; LLM çıktısı **asla doğrudan SQL olarak çalıştırılmaz**.
- İlgili kanal için izni (opt-in) olmayan kullanıcıya o kanaldan mesaj gönderilmez.

### İçerik (Content)
- İçerik kanal limitlerine uymalıdır:
  - **SMS:** En fazla 160 karakter
  - **Email Konusu (Subject):** En fazla 80 karakter
- `{{first_name}}` gibi kişiselleştirme değişkenleri desteklenir.

### Gönderim (Delivery)
- Asenkron kuyruk yapısı kullanılmalıdır.
- Kanal başına **saniyede en fazla 100 mesaj** gönderim limiti uygulanmalıdır.
- **Idempotency:** Aynı kişiye aynı mesaj iki kez gönderilmez.
- Uygun bir **retry stratejisi** tasarlanmalıdır.

### Takip (Observability & Tracking)
- Canlı gönderim durumu dashboard'u
- `/metrics` ve `/health` endpoint'leri

---

## AI Gereksinimleri
- **Doğrulama:** Claude'un çıktısı yapılandırılmış (JSON) olmalı ve backend'de şema/limit kontrolünden geçirilmelidir.
- **Test Edilebilirlik:** Testler gerçek API key olmadan, mock bir LLM ile çalışabilmelidir.

---

## Kaynaklar & Altyapı Gereksinimleri
- **Claude API Key:** Uygulama key'i `.env` dosyasındaki `ANTHROPIC_API_KEY` değişkeninden okumalı; repoda `.env.example` yer almalıdır.
- **Sahte Kullanıcı Verisi (Seed):** Birkaç bin kullanıcılık gerçekçi seed verisi (ad, email, telefon, şehir, sepet/alışveriş geçmişi, kanal izinleri vb.).
- **Mock SMS/Email Provider:** Gerçek bir servisi taklit eden; retry ve rate limit mantığını test edebilmek için zaman zaman hata (`5xx`), gecikme ve `429 Too Many Requests` döndüren servis.

---

## Teknoloji Kısıtları
- **Frontend:** Vue.js
- **Backend:** Go veya PHP
- **Veritabanı, Kuyruk ve Kütüphaneler:** Geliştirici seçimi

---

## Teslim Edilecekler
- GitHub veya GitLab repository
- `docker compose up` ile tek komutla kurulum (seed verisi ve mock provider dahil)
- `make test` ile çalışan testler
- `README.md`: Kurulum adımları ve kısa mimari özeti
- `DECISIONS.md`: Önemli teknik kararlar ve gerekçeleri
- `ai-sessions/`: Claude session export'ları (`CLAUDE.md` veya `/export` çıktıları; API key ve kişisel bilgiler temizlenmiş olmalı)

*Kapsam Notu: Her şeyi yapmak yerine çekirdek akışı sağlam yapmak önceliklidir. Yetiştirilemeyen veya kapsam dışı bırakılan noktalar `README.md` içinde belirtilmelidir.*

---

## Bonus (İsteğe Bağlı)
- Zamanlanmış gönderim
- A/B varyantları
- Kullanıcının diline göre içerik
- CI pipeline

---

## Değerlendirme Ağırlıkları
- **LLM Entegrasyonu:** %25
- **Mimari ve Kararlar:** %20
- **Backend Güvenilirliği:** %20
- **Frontend:** %20
- **Test ve Kod Kalitesi:** %15