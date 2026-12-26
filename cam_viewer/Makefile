CC ?= gcc
CFLAGS ?= -O2 -Wall -Wextra -static

.PHONY: all clean

all: beni_cam_stream

beni_cam_stream: beni_cam_stream.c
	$(CC) $(CFLAGS) $< -o $@

clean:
	rm -f beni_cam_stream
