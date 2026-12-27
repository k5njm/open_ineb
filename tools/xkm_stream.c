/*
 * Minimal read-only streaming helper using Mondo's shipped libkeymanager_ca.so.0.new
 * to:
 *   1. Sign an OTA key-envelope challenge via OP-TEE (xkm_identity_sign_challenge_der)
 *   2. Stream-decrypt an SK3 64KiB-chunked OTA payload stdin -> stdout
 *      (xkm_legacy_ota_open + xkm_legacy_ota_decrypt_chunk) with zero flash/disk writes.
 */
#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef int (*fn_identity_open)(void **ctx);
typedef int (*fn_close)(void *ctx);
typedef int (*fn_sign_der)(void *ctx, const uint8_t *msg, size_t msg_len,
                           uint8_t *der, size_t *der_len);
typedef int (*fn_sign_raw)(void *ctx, const uint8_t *msg, size_t msg_len,
                           uint8_t *rs64, size_t *rs_len);
typedef int (*fn_device_attest)(const uint8_t challenge[32], uint8_t out966[966]);
typedef int (*fn_get_cert_der)(void *ctx, uint8_t *der, size_t *der_len);
typedef int (*fn_legacy_open)(const uint8_t *sec, size_t sec_len,
                              const uint8_t *sec_sig,
                              const uint8_t *env, size_t env_len,
                              const uint8_t *k1, size_t k1_len,
                              void **out_ctx);
typedef int (*fn_legacy_dec)(void *ctx, uint32_t file_idx, uint64_t chunk_idx,
                             uint64_t plain_size, uint32_t chunk_count,
                             const uint8_t *in_buf, size_t in_len,
                             uint8_t *out_buf, size_t *out_len);
typedef int (*fn_legacy_close)(void *ctx);

static uint8_t *read_all(const char *path, size_t *out_len) {
    FILE *f = fopen(path, "rb");
    if (!f) { perror(path); return NULL; }
    fseek(f, 0, SEEK_END);
    long n = ftell(f);
    fseek(f, 0, SEEK_SET);
    if (n <= 0) { fclose(f); return NULL; }
    uint8_t *buf = malloc((size_t)n);
    if (!buf) { fclose(f); return NULL; }
    if (fread(buf, 1, (size_t)n, f) != (size_t)n) { free(buf); fclose(f); return NULL; }
    fclose(f);
    *out_len = (size_t)n;
    return buf;
}

static int read_exact(FILE *f, uint8_t *buf, size_t n) {
    size_t got = 0;
    while (got < n) {
        size_t r = fread(buf + got, 1, n - got, f);
        if (r == 0) return -1;
        got += r;
    }
    return 0;
}

int main(int argc, char **argv) {
    if (argc < 3) {
        fprintf(stderr, "usage: %s <libkeymanager.so> sign <raw|hex> <msg>\n", argv[0]);
        fprintf(stderr, "       %s <libkeymanager.so> decrypt <sec> <sig> <env> <k1> <idx> <plain_size> <chunks>\n", argv[0]);
        return 2;
    }
    void *lib = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
    if (!lib) {
        fprintf(stderr, "dlopen(%s) failed: %s\n", argv[1], dlerror());
        return 1;
    }

    if (strcmp(argv[2], "cert") == 0) {
        fn_identity_open f_open = (fn_identity_open)dlsym(lib, "xkm_identity_open");
        fn_get_cert_der f_cert = (fn_get_cert_der)dlsym(lib, "xkm_identity_get_cert_der");
        fn_close f_close = (fn_close)dlsym(lib, "xkm_close");
        if (!f_open || !f_cert || !f_close) {
            fprintf(stderr, "missing cert symbols\n");
            return 1;
        }
        void *ctx = NULL;
        int rc = f_open(&ctx);
        if (rc != 0 || !ctx) {
            fprintf(stderr, "xkm_identity_open rc=%d\n", rc);
            return 1;
        }
        uint8_t der[4096];
        size_t der_len = sizeof(der);
        rc = f_cert(ctx, der, &der_len);
        f_close(ctx);
        if (rc != 0) {
            fprintf(stderr, "xkm_identity_get_cert_der rc=%d\n", rc);
            return 1;
        }
        if (der_len > sizeof(der)) {
            fprintf(stderr, "invalid der_len=%zu\n", der_len);
            return 1;
        }
        for (size_t i = 0; i < der_len; i++) printf("%02x", der[i]);
        printf("\n");
        return 0;
    }

    if (strcmp(argv[2], "attest") == 0 && argc == 4) {
        fn_device_attest f_attest = (fn_device_attest)dlsym(lib, "xkm_security_device_attest");
        if (!f_attest) { fprintf(stderr, "missing xkm_security_device_attest\n"); return 1; }
        if (strlen(argv[3]) != 64) { fprintf(stderr, "challenge must be 64 hex chars\n"); return 2; }
        uint8_t ch[32];
        for (int i = 0; i < 32; i++) {
            unsigned int b = 0;
            sscanf(argv[3] + 2 * i, "%02x", &b);
            ch[i] = (uint8_t)b;
        }
        uint8_t out[966];
        memset(out, 0, sizeof(out));
        int rc = f_attest(ch, out);
        if (rc != 0) { fprintf(stderr, "xkm_security_device_attest rc=%d\n", rc); return 1; }
        uint16_t cert_len = (uint16_t)(out[0] | ((uint16_t)out[1] << 8));
        if (cert_len > 0x384) {
            fprintf(stderr, "invalid cert_len=%u (max %u)\n", cert_len, 0x384u);
            return 1;
        }
        for (uint16_t i = 0; i < cert_len; i++) printf("%02x", out[2 + i]);
        printf("\n");
        for (int i = 0; i < 64; i++) printf("%02x", out[0x386 + i]);
        printf("\n");
        return 0;
    }

    if (strcmp(argv[2], "sign_rs") == 0 && argc == 5) {
        fn_identity_open f_open = (fn_identity_open)dlsym(lib, "xkm_identity_open");
        fn_sign_raw f_sign = (fn_sign_raw)dlsym(lib, "xkm_identity_sign_challenge");
        fn_close f_close = (fn_close)dlsym(lib, "xkm_close");
        if (!f_open || !f_sign || !f_close) { fprintf(stderr, "missing identity symbols\n"); return 1; }
        uint8_t msg[512];
        size_t msg_len = 0;
        if (strcmp(argv[3], "hex") == 0) {
            size_t sl = strlen(argv[4]);
            if (sl % 2 != 0 || sl / 2 > sizeof(msg)) {
                fprintf(stderr, "invalid hex message length: %zu\n", sl);
                return 2;
            }
            for (size_t i = 0; i < sl / 2; i++) {
                unsigned int b = 0;
                sscanf(argv[4] + 2 * i, "%02x", &b);
                msg[i] = (uint8_t)b;
            }
            msg_len = sl / 2;
        } else {
            msg_len = strlen(argv[4]);
            if (msg_len > sizeof(msg)) {
                fprintf(stderr, "message too long: %zu > %zu\n", msg_len, sizeof(msg));
                return 2;
            }
            memcpy(msg, argv[4], msg_len);
        }
        void *ctx = NULL;
        int rc = f_open(&ctx);
        if (rc != 0 || !ctx) { fprintf(stderr, "xkm_identity_open rc=%d\n", rc); return 1; }
        uint8_t rs[64];
        size_t rs_len = sizeof(rs);
        rc = f_sign(ctx, msg, msg_len, rs, &rs_len);
        f_close(ctx);
        if (rc != 0) { fprintf(stderr, "xkm_identity_sign_challenge rc=%d\n", rc); return 1; }
        if (rs_len > sizeof(rs)) { fprintf(stderr, "invalid rs_len=%zu\n", rs_len); return 1; }
        for (size_t i = 0; i < rs_len; i++) printf("%02x", rs[i]);
        printf("\n");
        return 0;
    }

    if (strcmp(argv[2], "sign") == 0 && argc == 5) {
        fn_identity_open f_open = (fn_identity_open)dlsym(lib, "xkm_identity_open");
        fn_sign_der f_sign = (fn_sign_der)dlsym(lib, "xkm_identity_sign_challenge_der");
        fn_close f_close = (fn_close)dlsym(lib, "xkm_close");
        if (!f_open || !f_sign || !f_close) {
            fprintf(stderr, "missing identity symbols\n");
            return 1;
        }
        uint8_t msg[512];
        size_t msg_len = 0;
        if (strcmp(argv[3], "hex") == 0) {
            size_t sl = strlen(argv[4]);
            if (sl % 2 != 0 || sl / 2 > sizeof(msg)) return 2;
            for (size_t i = 0; i < sl / 2; i++) {
                unsigned int b = 0;
                sscanf(argv[4] + 2 * i, "%02x", &b);
                msg[i] = (uint8_t)b;
            }
            msg_len = sl / 2;
        } else {
            msg_len = strlen(argv[4]);
            if (msg_len > sizeof(msg)) return 2;
            memcpy(msg, argv[4], msg_len);
        }
        void *ctx = NULL;
        int rc = f_open(&ctx);
        if (rc != 0 || !ctx) {
            fprintf(stderr, "xkm_identity_open rc=%d\n", rc);
            return 1;
        }
        uint8_t der[128];
        size_t der_len = sizeof(der);
        rc = f_sign(ctx, msg, msg_len, der, &der_len);
        f_close(ctx);
        if (rc != 0) {
            fprintf(stderr, "xkm_identity_sign_challenge_der rc=%d\n", rc);
            return 1;
        }
        for (size_t i = 0; i < der_len; i++) printf("%02x", der[i]);
        printf("\n");
        return 0;
    }

    if (strcmp(argv[2], "probe_ota") == 0) {
        typedef int (*fn_open)(void **ctx, int id);
        typedef int (*fn_probe)(void *ctx, uint32_t out[4], uint32_t *tee_rc, uint32_t *origin);
        fn_open f_open = (fn_open)dlsym(lib, "xkm_open");
        fn_probe f_probe = (fn_probe)dlsym(lib, "xkm_probe_ota_key_status");
        fn_close f_close = (fn_close)dlsym(lib, "xkm_close");
        if (!f_open || !f_probe || !f_close) {
            fprintf(stderr, "missing probe_ota symbols\n");
            return 1;
        }
        void *c1 = NULL;
        int ro = f_open(&c1, 1);
        fprintf(stderr, "xkm_open(1)=%d\n", ro);
        if (ro == 0) {
            uint32_t st[4] = {0}, tee_rc = 0, orig = 0;
            int rp = f_probe(c1, st, &tee_rc, &orig);
            fprintf(stderr, "xkm_probe_ota_key_status=%d tee_rc=0x%x orig=%u ver=%u ready=%u chunk=%u max_rec=%u\n",
                    rp, tee_rc, orig, st[0], st[1], st[2], st[3]);
            f_close(c1);
        }
        return 0;
    }

    if (strcmp(argv[2], "probe") == 0 && argc == 4) {
        typedef int (*fn_open)(void **ctx, int id);
        typedef int (*fn_load_blob)(void *ctx, const char *name, uint8_t *buf, size_t *len, int flags);
        typedef int (*fn_ecdh)(void *ctx, const char *name, const uint8_t *peer, size_t peer_len, uint8_t *out, size_t *out_len);
        fn_open f_open = (fn_open)dlsym(lib, "xkm_open");
        fn_close f_close = (fn_close)dlsym(lib, "xkm_close");
        fn_load_blob f_load = (fn_load_blob)dlsym(lib, "xkm_load_blob");
        fn_ecdh f_ecdh = (fn_ecdh)dlsym(lib, "xkm_ecdh_ble");
        if (!f_open || !f_close || !f_load || !f_ecdh) {
            fprintf(stderr, "missing probe symbols\n");
            return 1;
        }
        size_t env_len = 0;
        uint8_t *env = read_all(argv[3], &env_len);
        void *c2 = NULL, *c6 = NULL;
        int r2 = f_open(&c2, 2);
        fprintf(stderr, "xkm_open(2)=%d\n", r2);
        if (r2 == 0) {
            uint8_t b[4096]; size_t bl = sizeof(b);
            int rl = f_load(c2, "device_cert", b, &bl, 1);
            fprintf(stderr, "xkm_load_blob(device_cert)=%d len=%zu\n", rl, bl);
            f_close(c2);
        }
        for (int cid = 0; cid <= 8; cid++) {
            c6 = NULL;
            int r6 = f_open(&c6, cid);
            if (r6 == 0 && env && env_len == 675) {
                uint8_t sh[64]; size_t sl = 32;
                int re = f_ecdh(c6, "device_key", env + 0x26, 65, sh, &sl);
                fprintf(stderr, "cid=%d open=%d ecdh(device_key)=%d len=%zu\n", cid, r6, re, sl);
                f_close(c6);
            } else {
                fprintf(stderr, "cid=%d open=%d\n", cid, r6);
                if (r6 == 0 && c6) f_close(c6);
            }
        }
        free(env);
        return 0;
    }

    if (strcmp(argv[2], "ta_decrypt_seq") == 0 && argc >= 9 && ((argc - 6) % 4) == 0) {
        typedef int (*fn_open)(void **ctx, int id);
        typedef int (*fn_probe)(void *ctx, uint32_t out[4], uint32_t *tee_rc, uint32_t *origin);
        typedef int (*fn_import_env)(void *ctx, const uint8_t *env, size_t env_len);
        typedef int (*fn_open_pkg)(void *ctx, const uint8_t *sec, size_t sec_len,
                                   const uint8_t *sig, uint32_t *pkg_handle);
        typedef int (*fn_dec_chunk)(void *ctx, uint32_t pkg_handle, uint32_t file_idx,
                                    const uint8_t *in_buf, size_t in_len,
                                    uint8_t *out_buf, size_t *out_len);
        typedef int (*fn_close_pkg)(void *ctx, uint32_t pkg_handle, uint32_t abort_flag);

        fn_open f_open = (fn_open)dlsym(lib, "xkm_open");
        fn_close f_close = (fn_close)dlsym(lib, "xkm_close");
        fn_probe f_probe = (fn_probe)dlsym(lib, "xkm_probe_ota_key_status");
        fn_import_env f_imp = (fn_import_env)dlsym(lib, "xkm_import_ota_key_envelope");
        fn_open_pkg f_open_pkg = (fn_open_pkg)dlsym(lib, "xkm_open_ota_package");
        fn_dec_chunk f_dec = (fn_dec_chunk)dlsym(lib, "xkm_decrypt_ota_chunk");
        fn_close_pkg f_close_pkg = (fn_close_pkg)dlsym(lib, "xkm_close_ota_package");
        if (!f_open || !f_close || !f_probe || !f_imp || !f_open_pkg || !f_dec || !f_close_pkg) {
            fprintf(stderr, "missing TA ota symbols\n");
            return 1;
        }
        size_t sec_len, sig_len, env_len;
        uint8_t *sec = read_all(argv[3], &sec_len);
        uint8_t *sig = read_all(argv[4], &sig_len);
        uint8_t *env = read_all(argv[5], &env_len);
        if (!sec || !sig || !env || sig_len != 512 || env_len != 675) {
            fprintf(stderr, "bad input sizes\n");
            return 1;
        }
        void *c1 = NULL;
        int rc = f_open(&c1, 1);
        if (rc != 0 || !c1) { fprintf(stderr, "xkm_open(1) rc=%d\n", rc); return 1; }

        uint32_t st[4] = {0}, tee_rc = 0, orig = 0;
        rc = f_probe(c1, st, &tee_rc, &orig);
        if (rc != 0) { fprintf(stderr, "probe rc=%d tee=0x%x\n", rc, tee_rc); f_close(c1); return 1; }
        if (st[1] == 0) {
            rc = f_imp(c1, env, env_len);
            fprintf(stderr, "xkm_import_ota_key_envelope rc=%d\n", rc);
            if (rc != 0) { f_close(c1); return 1; }
        }

        uint32_t pkg = 0;
        rc = f_open_pkg(c1, sec, sec_len, sig, &pkg);
        if (rc != 0 || pkg == 0) {
            fprintf(stderr, "xkm_open_ota_package rc=%d pkg=%u\n", rc, pkg);
            f_close(c1);
            return 1;
        }
        fprintf(stderr, "TA OTA package opened (handle=%u)!\n", pkg);

        uint8_t in_buf[8 + 65536 + 16];
        uint8_t out_buf[65536];
        for (int a = 6; a < argc; a += 4) {
            uint32_t file_idx = (uint32_t)strtoul(argv[a], NULL, 10);
            uint64_t plain_size = (uint64_t)strtoull(argv[a + 1], NULL, 10);
            uint32_t chunk_count = (uint32_t)strtoul(argv[a + 2], NULL, 10);
            int emit = atoi(argv[a + 3]);
            fprintf(stderr, "  file_idx=%u plain=%llu chunks=%u emit=%d\n",
                    file_idx, (unsigned long long)plain_size, chunk_count, emit);
            for (uint32_t c = 0; c < chunk_count; c++) {
                uint64_t rem = plain_size - ((uint64_t)c << 16);
                size_t p_len = rem > 65536 ? 65536 : (size_t)rem;
                size_t ct_len = p_len + 16;
                uint64_t be_c = __builtin_bswap64((uint64_t)c);
                memcpy(in_buf, &be_c, 8);
                if (read_exact(stdin, in_buf + 8, ct_len) != 0) {
                    fprintf(stderr, "unexpected EOF at file %u chunk %u\n", file_idx, c);
                    f_close_pkg(c1, pkg, 1);
                    f_close(c1);
                    return 1;
                }
                size_t out_len = sizeof(out_buf);
                rc = f_dec(c1, pkg, file_idx, in_buf, 8 + ct_len, out_buf, &out_len);
                if (rc != 0 || out_len != p_len) {
                    fprintf(stderr, "ta decrypt failed at file %u chunk %u rc=%d out_len=%zu exp=%zu\n",
                            file_idx, c, rc, out_len, p_len);
                    f_close_pkg(c1, pkg, 1);
                    f_close(c1);
                    return 1;
                }
                if (emit) {
                    if (fwrite(out_buf, 1, out_len, stdout) != out_len) {
                        perror("fwrite");
                        f_close_pkg(c1, pkg, 1);
                        f_close(c1);
                        return 1;
                    }
                    if ((c & 1023) == 1023) {
                        fprintf(stderr, "    progress: %u / %u chunks\n", c + 1, chunk_count);
                    }
                }
            }
        }
        fflush(stdout);
        f_close_pkg(c1, pkg, 1);
        f_close(c1);
        fprintf(stderr, "TA sequential streaming decryption complete!\n");
        return 0;
    }

    if (strcmp(argv[2], "ta_decrypt") == 0 && argc == 9) {
        typedef int (*fn_open)(void **ctx, int id);
        typedef int (*fn_probe)(void *ctx, uint32_t out[4], uint32_t *tee_rc, uint32_t *origin);
        typedef int (*fn_import_env)(void *ctx, const uint8_t *env, size_t env_len);
        typedef int (*fn_open_pkg)(void *ctx, const uint8_t *sec, size_t sec_len,
                                   const uint8_t *sig, uint32_t *pkg_handle);
        typedef int (*fn_dec_chunk)(void *ctx, uint32_t pkg_handle, uint32_t file_idx,
                                    const uint8_t *in_buf, size_t in_len,
                                    uint8_t *out_buf, size_t *out_len);
        typedef int (*fn_close_pkg)(void *ctx, uint32_t pkg_handle, uint32_t abort_flag);

        fn_open f_open = (fn_open)dlsym(lib, "xkm_open");
        fn_close f_close = (fn_close)dlsym(lib, "xkm_close");
        fn_probe f_probe = (fn_probe)dlsym(lib, "xkm_probe_ota_key_status");
        fn_import_env f_imp = (fn_import_env)dlsym(lib, "xkm_import_ota_key_envelope");
        fn_open_pkg f_open_pkg = (fn_open_pkg)dlsym(lib, "xkm_open_ota_package");
        fn_dec_chunk f_dec = (fn_dec_chunk)dlsym(lib, "xkm_decrypt_ota_chunk");
        fn_close_pkg f_close_pkg = (fn_close_pkg)dlsym(lib, "xkm_close_ota_package");
        if (!f_open || !f_close || !f_probe || !f_imp || !f_open_pkg || !f_dec || !f_close_pkg) {
            fprintf(stderr, "missing TA ota symbols\n");
            return 1;
        }
        size_t sec_len, sig_len, env_len;
        uint8_t *sec = read_all(argv[3], &sec_len);
        uint8_t *sig = read_all(argv[4], &sig_len);
        uint8_t *env = read_all(argv[5], &env_len);
        if (!sec || !sig || !env || sig_len != 512 || env_len != 675) {
            fprintf(stderr, "bad input sizes\n");
            return 1;
        }
        uint32_t file_idx = (uint32_t)strtoul(argv[6], NULL, 10);
        uint64_t plain_size = (uint64_t)strtoull(argv[7], NULL, 10);
        uint32_t chunk_count = (uint32_t)strtoul(argv[8], NULL, 10);

        void *c1 = NULL;
        int rc = f_open(&c1, 1);
        if (rc != 0 || !c1) { fprintf(stderr, "xkm_open(1) rc=%d\n", rc); return 1; }

        uint32_t st[4] = {0}, tee_rc = 0, orig = 0;
        rc = f_probe(c1, st, &tee_rc, &orig);
        if (rc != 0) { fprintf(stderr, "probe rc=%d tee=0x%x\n", rc, tee_rc); f_close(c1); return 1; }
        if (st[1] == 0) {
            rc = f_imp(c1, env, env_len);
            fprintf(stderr, "xkm_import_ota_key_envelope rc=%d\n", rc);
            if (rc != 0) { f_close(c1); return 1; }
        }

        uint32_t pkg = 0;
        rc = f_open_pkg(c1, sec, sec_len, sig, &pkg);
        if (rc != 0 || pkg == 0) {
            fprintf(stderr, "xkm_open_ota_package rc=%d pkg=%u\n", rc, pkg);
            f_close(c1);
            return 1;
        }
        fprintf(stderr, "TA OTA package opened (handle=%u)! Streaming %u chunks (%llu bytes)...\n",
                pkg, chunk_count, (unsigned long long)plain_size);

        uint8_t in_buf[8 + 65536 + 16];
        uint8_t out_buf[65536];
        for (uint32_t c = 0; c < chunk_count; c++) {
            uint64_t rem = plain_size - ((uint64_t)c << 16);
            size_t p_len = rem > 65536 ? 65536 : (size_t)rem;
            size_t ct_len = p_len + 16;
            uint64_t be_c = __builtin_bswap64((uint64_t)c);
            memcpy(in_buf, &be_c, 8);
            if (read_exact(stdin, in_buf + 8, ct_len) != 0) {
                fprintf(stderr, "unexpected EOF at chunk %u\n", c);
                f_close_pkg(c1, pkg, 1);
                f_close(c1);
                return 1;
            }
            size_t out_len = sizeof(out_buf);
            rc = f_dec(c1, pkg, file_idx, in_buf, 8 + ct_len, out_buf, &out_len);
            if (rc != 0 || out_len != p_len) {
                fprintf(stderr, "ta decrypt failed at chunk %u rc=%d out_len=%zu exp=%zu\n",
                        c, rc, out_len, p_len);
                f_close_pkg(c1, pkg, 1);
                f_close(c1);
                return 1;
            }
            if (fwrite(out_buf, 1, out_len, stdout) != out_len) {
                perror("fwrite");
                f_close_pkg(c1, pkg, 1);
                f_close(c1);
                return 1;
            }
            if ((c & 511) == 511) {
                fprintf(stderr, "  progress: %u / %u chunks\n", c + 1, chunk_count);
            }
        }
        fflush(stdout);
        f_close_pkg(c1, pkg, 0);
        f_close(c1);
        fprintf(stderr, "TA streaming decryption complete!\n");
        return 0;
    }

    if (strcmp(argv[2], "decrypt") == 0 && argc == 10) {
        fn_legacy_open f_open = (fn_legacy_open)dlsym(lib, "xkm_legacy_ota_open");
        fn_legacy_dec f_dec = (fn_legacy_dec)dlsym(lib, "xkm_legacy_ota_decrypt_chunk");
        fn_legacy_close f_close = (fn_legacy_close)dlsym(lib, "xkm_legacy_ota_close");
        if (!f_open || !f_dec || !f_close) {
            fprintf(stderr, "missing legacy ota symbols\n");
            return 1;
        }
        size_t sec_len, sig_len, env_len, k1_len;
        uint8_t *sec = read_all(argv[3], &sec_len);
        uint8_t *sig = read_all(argv[4], &sig_len);
        uint8_t *env = read_all(argv[5], &env_len);
        uint8_t *k1  = read_all(argv[6], &k1_len);
        if (!sec || !sig || !env || !k1) return 1;

        uint32_t file_idx = (uint32_t)strtoul(argv[7], NULL, 10);
        uint64_t plain_size = (uint64_t)strtoull(argv[8], NULL, 10);
        uint32_t chunk_count = (uint32_t)strtoul(argv[9], NULL, 10);

        void *ctx = NULL;
        int rc = f_open(sec, sec_len, sig, env, env_len, k1, k1_len, &ctx);
        if (rc != 0 || !ctx) {
            fprintf(stderr, "xkm_legacy_ota_open failed rc=%d\n", rc);
            return 1;
        }
        fprintf(stderr, "xkm_legacy_ota_open OK! Streaming %u chunks (%llu bytes)...\n",
                chunk_count, (unsigned long long)plain_size);

        uint8_t in_buf[65536 + 16];
        uint8_t out_buf[65536];
        for (uint32_t c = 0; c < chunk_count; c++) {
            uint64_t rem = plain_size - ((uint64_t)c << 16);
            size_t p_len = rem > 65536 ? 65536 : (size_t)rem;
            size_t in_len = p_len + 16;
            if (read_exact(stdin, in_buf, in_len) != 0) {
                fprintf(stderr, "unexpected EOF at chunk %u\n", c);
                f_close(ctx);
                return 1;
            }
            size_t out_len = sizeof(out_buf);
            rc = f_dec(ctx, file_idx, (uint64_t)c, plain_size, chunk_count,
                       in_buf, in_len, out_buf, &out_len);
            if (rc != 0 || out_len != p_len) {
                fprintf(stderr, "decrypt failed at chunk %u rc=%d out_len=%zu exp=%zu\n",
                        c, rc, out_len, p_len);
                f_close(ctx);
                return 1;
            }
            if (fwrite(out_buf, 1, out_len, stdout) != out_len) {
                perror("fwrite");
                f_close(ctx);
                return 1;
            }
        }
        fflush(stdout);
        f_close(ctx);
        fprintf(stderr, "Streaming decryption complete!\n");
        return 0;
    }

    fprintf(stderr, "invalid arguments\n");
    return 2;
}
