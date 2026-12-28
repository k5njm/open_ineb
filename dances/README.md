# Community Custom Dances for Beni (`dances/`)

Self-contained custom `MBA1` dance choreographies and `dance.json` manifests (`schema_version: 1`) for **Mondo Robotics Beni** (`LZ110`, `V26.12` overlay), managed on-device via [`tools/device_opt/beni-dance`](../tools/device_opt/beni-dance).

> **Audio & Copyright Note:** This repository distributes **only the original choreography (`.mba`, including 50 Hz body/gimbal motion tracks and 14-pixel RGBW eye animations) and `dance.json` metadata**. Copyrighted music `.wav` files are never committed (`dances/**/*.wav` is gitignored). Supply your own 48 kHz mono `S16_LE` WAV matching the `wav` filename in each `dance.json` — or install with `--allow-missing-wav` to run the choreography silently.

---

## Included Routines (`9001–9008`)

| ID | Slug | Title | Length | Safety | Glide Radius | BPM | Eye LED Theme | Default Pool |
| :---: | :--- | :--- | :---: | :---: | :---: | :---: | :--- | :---: |
| **`9001`** | [`mexican_hat`](mexican_hat/dance.json) | Mexican Hat Dance | `26.8 s` | **Counter-safe** | `0.00 m` | `120` | Tricolor fiesta | `203` (Head Press) |
| **`9002`** | [`disco`](disco/dance.json) | Disco — Stayin' Alive | `31.0 s` | Floor glide | `0.16 m` | `104` | Rainbow disco | `101` (Open Palm) |
| **`9003`** | [`daftpunk`](daftpunk/dance.json) | Robot Pop & Lock | `29.9 s` | Floor glide | `0.07 m` | `123` | Neon cyan/purple | `101` (Open Palm) |
| **`9004`** | [`cantina`](cantina/dance.json) | Cantina Band Groove | `30.0 s` | Floor glide | `0.16 m` | `133` | Warm cantina gold | `101` (Open Palm) |
| **`9005`** | [`jig`](jig/dance.json) | Irish Jig Reel | `30.5 s` | Floor glide | `0.15 m` | `105` | Emerald Celtic gold | `101` (Open Palm) |
| **`9006`** | [`twist`](twist/dance.json) | Let's Twist Again | `30.5 s` | Floor glide | `0.16 m` | `162` | Retro jukebox | `101` (Open Palm) |
| **`9007`** | [`rock`](rock/dance.json) | We Will Rock You | `31.0 s` | Floor glide | `0.16 m` | `81` | Arena red/gold | `101` (Open Palm) |
| **`9008`** | [`tequila`](tequila/dance.json) | Tequila Fiesta | `30.0 s` | Floor glide | `0.16 m` | `92` | Lime/gold fiesta | `101` (Open Palm) |

All 8 routines have **`jump = 0`** and return near their starting spot; `9001` (`mexican_hat`) is strictly in-place (`vel_x = 0`, `floor_radius_m = 0.0`) for countertops, while `9002–9008` stay within a tight `≤ 0.16 m` (`~6 in`) floor glide radius.

---

## Installing on Your Beni

1. **(Optional) Add matching 48 kHz mono WAV audio** into each dance directory using `ffmpeg` (matching the `wav` filename in `dance.json`, loudness-matched around `-14 LUFS`):
   ```bash
   ffmpeg -i your_track.mp3 -t 29.88 -ar 48000 -ac 1 -c:a pcm_s16le \
     dances/daftpunk/beni_9003_daftpunk.wav
   ```

2. **Copy `beni-dance` and your dance bundles onto Beni:**
   ```bash
   scp -O tools/device_opt/beni-dance beni:/blackbox/opt/bin/
   tar -C dances -cf - . | ssh beni 'mkdir -p /blackbox/opt/share/dances && tar -xf - -C /blackbox/opt/share/dances'
   ssh beni 'chmod +x /blackbox/opt/bin/beni-dance && /blackbox/opt/bin/beni-dance sync --allow-missing-wav'
   ```
   *(Drop `--allow-missing-wav` once you've added your `.wav` files to verify every soundtrack is present!)*

3. **Play, pin, or stop anytime:**
   ```bash
   # Trigger any dance directly on demand (in Ego Mode)
   ssh beni '/blackbox/opt/bin/beni-dance play daftpunk'

   # Smoothly stop the active dance + music (or push down on Beni's head with beni-gesture-follow!)
   ssh beni '/blackbox/opt/bin/beni-dance stop'

   # Pin a specific favorite to Head Press (203) — counter-safe guard requires --allow-floor for floor-glide dances
   ssh beni '/blackbox/opt/bin/beni-dance pin 203 mexican_hat'
   ssh beni '/blackbox/opt/bin/beni-dance pin 203 daftpunk --allow-floor'

   # Revert Head Press (203) cleanly back to stock V26.12 motions
   ssh beni '/blackbox/opt/bin/beni-dance pin 203 stock'
   ```

See [`docs/behaviors.md#67-custom-dance-manager--90009999-registry-beni-dance`](../docs/behaviors.md#67-custom-dance-manager--90009999-registry-beni-dance) for the full `dance.json` schema and Head-Press-to-Stop integration.
