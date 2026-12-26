#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#define PKT_MAGIC 0x42454E49u /* "BENI" */

/* Video & depth streams */
#define KIND_FRONT_H265      0u
#define KIND_STEREO_L        1u
#define KIND_STEREO_R        2u
#define KIND_DEPTH_RAW       3u

/* 1 Hz system telemetry */
#define KIND_CAM_STATUS      10u
#define KIND_PMU_DATA        11u
#define KIND_THERMALS        12u

/* High-rate HUD overlays (IMU / pose / tracking / gesture) */
#define KIND_CONTROL_STATUS  20u
#define KIND_CAMERA_IMU      21u
#define KIND_ROBOT_POSE      22u
#define KIND_TARGET_DATA     23u
#define KIND_PERSON_KPS      24u
#define KIND_TARGET_GESTURE  25u

#define RING_HDR_SIZE        0x180u

typedef struct __attribute__((packed)) {
    uint32_t magic;
    uint32_t kind;
    uint64_t seq;
    uint64_t pts_ns;
    uint32_t width;
    uint32_t height;
    uint32_t payload_len;
    uint32_t extra;
} pkt_hdr_t;

typedef struct {
    const char *path;
    int fd;
    uint8_t *base;
    size_t map_len;
    uint32_t hdr_size;
    uint32_t cap;
    uint32_t slot_size;
    uint64_t last_seq;
} shm_ring_t;

static volatile sig_atomic_t g_stop = 0;

static void on_sig(int s) {
    (void)s;
    g_stop = 1;
}

static uint64_t mono_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
}

static inline uint16_t rd_u16(const uint8_t *p) {
    uint16_t v;
    memcpy(&v, p, sizeof(v));
    return v;
}
static inline uint32_t rd_u32(const uint8_t *p) {
    uint32_t v;
    memcpy(&v, p, sizeof(v));
    return v;
}
static inline uint64_t rd_u64(const uint8_t *p) {
    uint64_t v;
    memcpy(&v, p, sizeof(v));
    return v;
}

static int write_all(int fd, const void *buf, size_t len) {
    const uint8_t *p = (const uint8_t *)buf;
    while (len > 0) {
        ssize_t n = write(fd, p, len);
        if (n < 0) {
            if (errno == EINTR) continue;
            return -1;
        }
        if (n == 0) return -1;
        p += (size_t)n;
        len -= (size_t)n;
    }
    return 0;
}

static int send_pkt(uint32_t kind, uint64_t seq, uint64_t pts_ns,
                    uint32_t w, uint32_t h, uint32_t extra,
                    const void *payload, uint32_t len) {
    pkt_hdr_t hdr;
    hdr.magic = PKT_MAGIC;
    hdr.kind = kind;
    hdr.seq = seq;
    hdr.pts_ns = pts_ns;
    hdr.width = w;
    hdr.height = h;
    hdr.payload_len = len;
    hdr.extra = extra;
    if (write_all(STDOUT_FILENO, &hdr, sizeof(hdr)) < 0) return -1;
    if (len > 0 && write_all(STDOUT_FILENO, payload, len) < 0) return -1;
    return 0;
}

static int ring_open(shm_ring_t *r, const char *path) {
    memset(r, 0, sizeof(*r));
    r->path = path;
    r->fd = open(path, O_RDONLY);
    if (r->fd < 0) return -1;
    struct stat st;
    if (fstat(r->fd, &st) < 0 || st.st_size < (off_t)RING_HDR_SIZE) {
        close(r->fd);
        r->fd = -1;
        return -1;
    }
    r->map_len = (size_t)st.st_size;
    void *p = mmap(NULL, r->map_len, PROT_READ, MAP_SHARED, r->fd, 0);
    if (p == MAP_FAILED) {
        close(r->fd);
        r->fd = -1;
        return -1;
    }
    r->base = (uint8_t *)p;
    r->cap = rd_u32(r->base + 0x10);
    r->slot_size = rd_u32(r->base + 0x14);
    uint32_t fmt_ver = rd_u32(r->base + 0x1c);
    r->hdr_size = RING_HDR_SIZE;
    if (fmt_ver >= 6u) {
        uint32_t off = rd_u32(r->base + 0x38);
        r->hdr_size = (off >= RING_HDR_SIZE && (size_t)off < r->map_len) ? off : 0x2c0u;
    }
    if (r->cap == 0 || r->slot_size == 0 ||
        (size_t)r->hdr_size + (size_t)r->cap * (size_t)r->slot_size > r->map_len) {
        munmap(r->base, r->map_len);
        close(r->fd);
        r->fd = -1;
        r->base = NULL;
        return -1;
    }
    r->last_seq = __atomic_load_n((const uint64_t *)r->base, __ATOMIC_ACQUIRE);
    return 0;
}

static void ring_close(shm_ring_t *r) {
    if (r->base) munmap(r->base, r->map_len);
    if (r->fd >= 0) close(r->fd);
    r->base = NULL;
    r->fd = -1;
}

/* Read specific 1-based sequence slot safely; returns payload len or -1 on overwrite/invalid */
static int ring_read_seq(shm_ring_t *r, uint64_t seq_1based, uint8_t *dst, uint32_t dst_cap) {
    if (!r->base || seq_1based == 0) return -1;
    uint64_t head_before = __atomic_load_n((const uint64_t *)r->base, __ATOMIC_ACQUIRE);
    if (seq_1based > head_before || head_before - seq_1based >= r->cap) return -1;

    uint32_t idx = (uint32_t)((seq_1based - 1u) % r->cap);
    const uint8_t *slot = r->base + r->hdr_size + (size_t)idx * (size_t)r->slot_size;
    uint32_t msg_len = rd_u32(slot);
    if (msg_len == 0 || msg_len > r->slot_size - 4u || msg_len > dst_cap) return -1;
    memcpy(dst, slot + 4u, msg_len);

    uint64_t head_after = __atomic_load_n((const uint64_t *)r->base, __ATOMIC_ACQUIRE);
    if (head_after - seq_1based >= r->cap) return -1;
    return (int)msg_len;
}

/* Forward the latest frame of an overlay ring if head advanced */
static int forward_latest_ring(shm_ring_t *r, uint32_t kind, uint8_t *buf, uint32_t buf_cap, uint64_t now) {
    if (!r->base) return 0;
    uint64_t head = __atomic_load_n((const uint64_t *)r->base, __ATOMIC_ACQUIRE);
    if (head == 0 || head == r->last_seq) return 0;
    int n = ring_read_seq(r, head, buf, buf_cap);
    if (n <= 0) return 0;
    r->last_seq = head;
    if (send_pkt(kind, head, now, 0, 0, 0, buf, (uint32_t)n) < 0) return -1;
    return 1;
}

static int read_phys_frame(int mem_fd, uint64_t phys_addr, uint8_t *dst, uint32_t size) {
    if (mem_fd < 0 || phys_addr == 0 || size == 0) return -1;
    long page_sz = sysconf(_SC_PAGESIZE);
    if (page_sz <= 0) page_sz = 4096;
    uint64_t page_mask = (uint64_t)page_sz - 1u;
    uint64_t aligned = phys_addr & ~page_mask;
    size_t offset = (size_t)(phys_addr & page_mask);
    size_t map_len = ((offset + (size_t)size + (size_t)page_mask) & ~(size_t)page_mask);

    void *m = mmap(NULL, map_len, PROT_READ, MAP_SHARED, mem_fd, (off_t)aligned);
    if (m == MAP_FAILED) return -1;
    memcpy(dst, (const uint8_t *)m + offset, size);
    munmap(m, map_len);
    return 0;
}

static int read_thermal_mc(const char *path) {
    int fd = open(path, O_RDONLY);
    if (fd < 0) return -1;
    char buf[32];
    ssize_t n = read(fd, buf, sizeof(buf) - 1);
    close(fd);
    if (n <= 0) return -1;
    buf[n] = '\0';
    return atoi(buf);
}

int main(int argc, char **argv) {
    int stereo_fps = 10;
    int depth_fps = 5;
    int overlay_hz = 20;
    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--stereo-fps") == 0 && i + 1 < argc) {
            stereo_fps = atoi(argv[++i]);
            if (stereo_fps < 0) stereo_fps = 0;
            if (stereo_fps > 30) stereo_fps = 30;
        } else if (strcmp(argv[i], "--depth-fps") == 0 && i + 1 < argc) {
            depth_fps = atoi(argv[++i]);
            if (depth_fps < 0) depth_fps = 0;
            if (depth_fps > 15) depth_fps = 15;
        } else if (strcmp(argv[i], "--overlay-hz") == 0 && i + 1 < argc) {
            overlay_hz = atoi(argv[++i]);
            if (overlay_hz < 1) overlay_hz = 1;
            if (overlay_hz > 60) overlay_hz = 60;
        }
    }

    signal(SIGPIPE, on_sig);
    signal(SIGTERM, on_sig);
    signal(SIGINT, on_sig);

    shm_ring_t r_front, r_left, r_right, r_depth, r_camst, r_pmu;
    shm_ring_t r_ctrl, r_cimu, r_pose, r_target, r_kps, r_gest;

    int ok_front  = (ring_open(&r_front,  "/dev/shm/md_bus_v2__data_image_head__front__encoded") == 0);
    int ok_left   = (ring_open(&r_left,   "/dev/shm/md_bus_v2__data_percept_image__l") == 0);
    int ok_right  = (ring_open(&r_right,  "/dev/shm/md_bus_v2__data_percept_image__r") == 0);
    int ok_depth  = (ring_open(&r_depth,  "/dev/shm/md_bus_v2__data_log_vae__depth__data") == 0);
    int ok_camst  = (ring_open(&r_camst,  "/dev/shm/md_bus_v2__status_camera_status") == 0);
    int ok_pmu    = (ring_open(&r_pmu,    "/dev/shm/md_bus_v2__data_pmu_data") == 0);
    int ok_ctrl   = (ring_open(&r_ctrl,   "/dev/shm/md_bus_v2__status_control_status") == 0);
    int ok_cimu   = (ring_open(&r_cimu,   "/dev/shm/md_bus_v2__data_camera_imu__data") == 0);
    int ok_pose   = (ring_open(&r_pose,   "/dev/shm/md_bus_v2__data_robot_pose__worldframe") == 0);
    int ok_target = (ring_open(&r_target, "/dev/shm/md_bus_v2__data_tracking_target__data") == 0);
    int ok_kps    = (ring_open(&r_kps,    "/dev/shm/md_bus_v2__data_target_person__keypoints") == 0);
    int ok_gest   = (ring_open(&r_gest,   "/dev/shm/md_bus_v2__data_target_gesture") == 0);

    int mem_fd = open("/dev/mem", O_RDONLY | O_SYNC);

    fprintf(stderr,
            "beni_cam_stream: front=%d left=%d right=%d depth=%d ctrl=%d cimu=%d pose=%d target=%d kps=%d gest=%d pmu=%d mem=%d stereo_fps=%d overlay_hz=%d\n",
            ok_front, ok_left, ok_right, ok_depth, ok_ctrl, ok_cimu, ok_pose,
            ok_target, ok_kps, ok_gest, ok_pmu, (mem_fd >= 0), stereo_fps, overlay_hz);

    /* Rewind front ring to catch the latest VPS/SPS/IDR keyframe right away */
    if (ok_front && r_front.last_seq > r_front.cap) {
        r_front.last_seq -= r_front.cap;
    } else if (ok_front) {
        r_front.last_seq = 0;
    }
    /* Reset overlay last_seq so first snapshot emits immediately */
    r_ctrl.last_seq = r_cimu.last_seq = r_pose.last_seq = 0;
    r_target.last_seq = r_kps.last_seq = r_gest.last_seq = 0;

    uint8_t *front_buf = (uint8_t *)malloc(1048576);
    uint8_t *meta_buf  = (uint8_t *)malloc(16384);
    uint8_t *frame_buf = (uint8_t *)malloc(640 * 480 * 2);
    if (!front_buf || !meta_buf || !frame_buf) {
        fprintf(stderr, "OOM\n");
        return 1;
    }

    uint64_t stereo_interval_ns  = stereo_fps > 0 ? (1000000000ull / (uint64_t)stereo_fps) : UINT64_MAX;
    uint64_t depth_interval_ns   = depth_fps  > 0 ? (1000000000ull / (uint64_t)depth_fps)  : UINT64_MAX;
    uint64_t overlay_interval_ns = 1000000000ull / (uint64_t)overlay_hz;

    uint64_t next_stereo_l_ns = 0;
    uint64_t next_stereo_r_ns = 0;
    uint64_t next_depth_ns    = 0;
    uint64_t next_overlay_ns  = 0;
    uint64_t next_telem_ns    = 0;

    while (!g_stop) {
        int did_work = 0;
        uint64_t now = mono_ns();

        /* 1. Front H.265: forward EVERY frame so decoder stays in sync */
        if (ok_front) {
            uint64_t head = __atomic_load_n((const uint64_t *)r_front.base, __ATOMIC_ACQUIRE);
            if (head > r_front.last_seq) {
                if (head - r_front.last_seq > r_front.cap) {
                    r_front.last_seq = head - r_front.cap;
                }
                while (r_front.last_seq < head && !g_stop) {
                    uint64_t s = ++r_front.last_seq;
                    int n = ring_read_seq(&r_front, s, front_buf, 1048576);
                    if (n >= 0x44) {
                        uint64_t fseq = rd_u64(front_buf + 0x08);
                        uint64_t fpts = rd_u64(front_buf + 0x10);
                        uint32_t nlen = rd_u32(front_buf + 0x30);
                        uint16_t w    = rd_u16(front_buf + 0x34);
                        uint16_t h    = rd_u16(front_buf + 0x36);
                        if (nlen > 0 && (uint32_t)n >= 0x40u + nlen) {
                            if (send_pkt(KIND_FRONT_H265, fseq, fpts, w, h, (uint32_t)s,
                                         front_buf + 0x40, nlen) < 0) {
                                g_stop = 1;
                                break;
                            }
                            did_work = 1;
                        }
                    }
                }
            }
        }

        /* 2. Stereo Left (raw 640x480 Y8 from /dev/mem) */
        if (ok_left && stereo_fps > 0 && mem_fd >= 0 && now >= next_stereo_l_ns) {
            uint64_t head = __atomic_load_n((const uint64_t *)r_left.base, __ATOMIC_ACQUIRE);
            if (head > r_left.last_seq) {
                int n = ring_read_seq(&r_left, head, meta_buf, 16384);
                if (n >= 0x90) {
                    uint32_t sz   = rd_u32(meta_buf + 0x38);
                    uint64_t phys = rd_u64(meta_buf + 0x58);
                    uint16_t w    = rd_u16(meta_buf + 0x78);
                    uint16_t h    = rd_u16(meta_buf + 0x7a);
                    uint64_t fseq = rd_u64(meta_buf + 0x80);
                    uint64_t fpts = rd_u64(meta_buf + 0x88);
                    if (sz > 0 && sz <= 640 * 480 * 2 && phys != 0) {
                        if (read_phys_frame(mem_fd, phys, frame_buf, sz) == 0) {
                            if (send_pkt(KIND_STEREO_L, fseq, fpts, w, h, (uint32_t)(phys & 0xFFFFFFFFu),
                                         frame_buf, sz) < 0) {
                                g_stop = 1;
                            }
                            r_left.last_seq = head;
                            next_stereo_l_ns = now + stereo_interval_ns;
                            did_work = 1;
                        }
                    }
                }
            }
        }

        /* 3. Stereo Right (raw 640x480 Y8 from /dev/mem) */
        if (ok_right && stereo_fps > 0 && mem_fd >= 0 && now >= next_stereo_r_ns) {
            uint64_t head = __atomic_load_n((const uint64_t *)r_right.base, __ATOMIC_ACQUIRE);
            if (head > r_right.last_seq) {
                int n = ring_read_seq(&r_right, head, meta_buf, 16384);
                if (n >= 0x90) {
                    uint32_t sz   = rd_u32(meta_buf + 0x38);
                    uint64_t phys = rd_u64(meta_buf + 0x58);
                    uint16_t w    = rd_u16(meta_buf + 0x78);
                    uint16_t h    = rd_u16(meta_buf + 0x7a);
                    uint64_t fseq = rd_u64(meta_buf + 0x80);
                    uint64_t fpts = rd_u64(meta_buf + 0x88);
                    if (sz > 0 && sz <= 640 * 480 * 2 && phys != 0) {
                        if (read_phys_frame(mem_fd, phys, frame_buf, sz) == 0) {
                            if (send_pkt(KIND_STEREO_R, fseq, fpts, w, h, (uint32_t)(phys & 0xFFFFFFFFu),
                                         frame_buf, sz) < 0) {
                                g_stop = 1;
                            }
                            r_right.last_seq = head;
                            next_stereo_r_ns = now + stereo_interval_ns;
                            did_work = 1;
                        }
                    }
                }
            }
        }

        /* 4. Depth map (80x60 uint16 + header from vae_depth_data) */
        if (ok_depth && depth_fps > 0 && now >= next_depth_ns) {
            uint64_t head = __atomic_load_n((const uint64_t *)r_depth.base, __ATOMIC_ACQUIRE);
            if (head > r_depth.last_seq) {
                int n = ring_read_seq(&r_depth, head, meta_buf, 16384);
                if (n >= 0x74 + 80 * 60 * 2) {
                    uint16_t w = rd_u16(meta_buf + 0x60);
                    uint16_t h = rd_u16(meta_buf + 0x62);
                    if (w == 80 && h == 60) {
                        uint64_t dpts = rd_u64(meta_buf + 0x34);
                        if (send_pkt(KIND_DEPTH_RAW, head, dpts, w, h, 0, meta_buf, (uint32_t)n) < 0) {
                            g_stop = 1;
                        }
                        r_depth.last_seq = head;
                        next_depth_ns = now + depth_interval_ns;
                        did_work = 1;
                    }
                }
            }
        }

        /* 5. High-rate overlays: attitude, gimbal IMU, world pose, target bboxes, keypoints, gesture */
        if (now >= next_overlay_ns && !g_stop) {
            next_overlay_ns = now + overlay_interval_ns;
            int rc = 0;
            if (ok_ctrl   && (rc = forward_latest_ring(&r_ctrl,   KIND_CONTROL_STATUS, meta_buf, 16384, now)) < 0) g_stop = 1; else if (rc > 0) did_work = 1;
            if (ok_cimu   && !g_stop && (rc = forward_latest_ring(&r_cimu,   KIND_CAMERA_IMU,     meta_buf, 16384, now)) < 0) g_stop = 1; else if (rc > 0) did_work = 1;
            if (ok_pose   && !g_stop && (rc = forward_latest_ring(&r_pose,   KIND_ROBOT_POSE,     meta_buf, 16384, now)) < 0) g_stop = 1; else if (rc > 0) did_work = 1;
            if (ok_target && !g_stop && (rc = forward_latest_ring(&r_target, KIND_TARGET_DATA,    meta_buf, 16384, now)) < 0) g_stop = 1; else if (rc > 0) did_work = 1;
            if (ok_kps    && !g_stop && (rc = forward_latest_ring(&r_kps,    KIND_PERSON_KPS,     meta_buf, 16384, now)) < 0) g_stop = 1; else if (rc > 0) did_work = 1;
            if (ok_gest   && !g_stop && (rc = forward_latest_ring(&r_gest,   KIND_TARGET_GESTURE, meta_buf, 16384, now)) < 0) g_stop = 1; else if (rc > 0) did_work = 1;
        }

        /* 6. System telemetry (1 Hz) */
        if (now >= next_telem_ns && !g_stop) {
            next_telem_ns = now + 1000000000ull;
            if (ok_camst) {
                uint64_t head = __atomic_load_n((const uint64_t *)r_camst.base, __ATOMIC_ACQUIRE);
                if (head > 0) {
                    int n = ring_read_seq(&r_camst, head, meta_buf, 16384);
                    if (n > 0 && send_pkt(KIND_CAM_STATUS, head, now, 0, 0, 0, meta_buf, (uint32_t)n) < 0) {
                        g_stop = 1;
                    }
                }
            }
            if (ok_pmu && !g_stop) {
                uint64_t head = __atomic_load_n((const uint64_t *)r_pmu.base, __ATOMIC_ACQUIRE);
                if (head > 0) {
                    int n = ring_read_seq(&r_pmu, head, meta_buf, 16384);
                    if (n > 0 && send_pkt(KIND_PMU_DATA, head, now, 0, 0, 0, meta_buf, (uint32_t)n) < 0) {
                        g_stop = 1;
                    }
                }
            }
            if (!g_stop) {
                int32_t temps[2];
                temps[0] = read_thermal_mc("/sys/class/thermal/thermal_zone0/temp");
                temps[1] = read_thermal_mc("/sys/class/thermal/thermal_zone1/temp");
                if (send_pkt(KIND_THERMALS, 0, now, 0, 0, 0, temps, sizeof(temps)) < 0) {
                    g_stop = 1;
                }
            }
        }

        if (!did_work) {
            usleep(4000); /* 4ms idle poll */
        }
    }

    free(front_buf);
    free(meta_buf);
    free(frame_buf);
    if (mem_fd >= 0) close(mem_fd);
    ring_close(&r_front);
    ring_close(&r_left);
    ring_close(&r_right);
    ring_close(&r_depth);
    ring_close(&r_camst);
    ring_close(&r_pmu);
    ring_close(&r_ctrl);
    ring_close(&r_cimu);
    ring_close(&r_pose);
    ring_close(&r_target);
    ring_close(&r_kps);
    ring_close(&r_gest);
    return 0;
}
