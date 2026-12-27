/*
 * beni-soc: Zero-dependency read-only battery telemetry reader for Beni (LZ110).
 * Reads /dev/shm/md_bus_v2__data_pmu_data and auto-detects both V26.11 (hdr=0x180)
 * and V26.12 (hdr=0x2c0) md_bus_v2 shared-memory ring layouts.
 *
 * Build: gcc -O2 -static -o beni-soc beni-soc.c
 */
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>

static int try_read_hdr(const uint8_t *b, size_t map_len, size_t hdr_sz,
                        uint64_t head, uint32_t cap, uint32_t sz) {
    if (!head || !cap || !sz) return 0;
    size_t idx = (size_t)((head - 1) % cap);
    size_t off = hdr_sz + idx * (size_t)sz;
    if (off + 4 + 0x34 > map_len) return 0;
    uint32_t mlen;
    memcpy(&mlen, b + off, 4);
    if (mlen < 0x34 || mlen > sz) return 0;
    const uint8_t *p = b + off + 4;
    uint16_t mv, dc;
    int16_t ma;
    uint8_t pct;
    memcpy(&mv, p + 0x2C, 2);
    memcpy(&ma, p + 0x2E, 2);
    pct = p[0x30];
    memcpy(&dc, p + 0x32, 2);
    if (mv < 8000 || mv > 20000 || pct > 100) return 0;
    printf("SOC: %u%% | Voltage: %.2f V | Current: %d mA | Pack Temp: %.1f C (seq=%llu, hdr=0x%zx)\n",
           pct, mv / 1000.0, (int)ma, dc / 10.0, (unsigned long long)head, hdr_sz);
    return 1;
}

int main(void) {
    int fd = open("/dev/shm/md_bus_v2__data_pmu_data", O_RDONLY);
    if (fd < 0) {
        perror("open pmu shm");
        return 1;
    }
    struct stat st;
    if (fstat(fd, &st) < 0 || st.st_size < 0x180) {
        close(fd);
        return 1;
    }
    uint8_t *b = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_SHARED, fd, 0);
    if (b == MAP_FAILED) {
        perror("mmap");
        close(fd);
        return 1;
    }
    uint64_t head = __atomic_load_n((const uint64_t *)b, __ATOMIC_ACQUIRE);
    uint32_t cap = *(const uint32_t *)(b + 0x10);
    uint32_t sz = *(const uint32_t *)(b + 0x14);
    /* Support both V26.11 (hdr=0x180) and V26.12 (hdr=0x2c0) md_bus_v2 ring layouts */
    int ok = try_read_hdr(b, (size_t)st.st_size, 0x180, head, cap, sz)
          || try_read_hdr(b, (size_t)st.st_size, 0x2c0, head, cap, sz);
    if (!ok) {
        fprintf(stderr, "unable to decode PMU ring (head=%llu cap=%u sz=%u)\n",
                (unsigned long long)head, cap, sz);
    }
    munmap(b, (size_t)st.st_size);
    close(fd);
    return ok ? 0 : 1;
}
