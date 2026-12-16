// Pico SDK SPI microSD + third-party FatFs fixture. It validates the
// emulator's SD card block model and host-directory FAT16/FAT32 backing
// against the FatFs implementation shipped with the Pico SDK's TinyUSB.
#include "pico/stdlib.h"
#include "hardware/spi.h"
#include "ff.h"
#include "diskio.h"
#include "stdio.h"
#include "string.h"

#define PIN_SCK 18
#define PIN_MOSI 19
#define PIN_MISO 20
#define PIN_CS 23
#define PIN_LED 25

static spi_inst_t *const bus = spi0;

static void cs(int level) { gpio_put(PIN_CS, level ? 1 : 0); }

static uint8_t xfer(uint8_t b) {
    uint8_t r = 0xFF;
    spi_write_read_blocking(bus, &b, &r, 1);
    return r;
}

static uint8_t sd_cmd(uint8_t cmd, uint32_t arg, uint8_t crc) {
    cs(0);
    xfer(0xFF);
    xfer(0x40 | cmd);
    xfer(arg >> 24);
    xfer(arg >> 16);
    xfer(arg >> 8);
    xfer(arg);
    xfer(crc);
    uint8_t r1 = 0xFF;
    for (int i = 0; i < 16; i++) {
        r1 = xfer(0xFF);
        if (!(r1 & 0x80)) break;
    }
    return r1;
}

static void sd_end(void) {
    cs(1);
    xfer(0xFF);
}

DSTATUS disk_status(BYTE pdrv) { (void)pdrv; return 0; }

DSTATUS disk_initialize(BYTE pdrv) {
    (void)pdrv;
    cs(1);
    for (int i = 0; i < 10; i++) xfer(0xFF);
    if (sd_cmd(0, 0, 0x95) != 0x01) {
        sd_end();
        return STA_NOINIT;
    }
    sd_end();

    uint8_t r = sd_cmd(8, 0x1AA, 0x87);
    if (r == 0x01) {
        for (int i = 0; i < 4; i++) xfer(0xFF);
    }
    sd_end();

    for (int i = 0; i < 2000; i++) {
        // CMD55 and the following ACMD41 share one CS assertion on the wire.
        if (sd_cmd(55, 0, 0xFF) > 1) {
            sd_end();
            return STA_NOINIT;
        }
        r = sd_cmd(41, 0x40000000, 0xFF);
        sd_end();
        if (r == 0) return 0;
    }
    return STA_NOINIT;
}

DRESULT disk_read(BYTE pdrv, BYTE *buff, LBA_t sector, UINT count) {
    (void)pdrv;
    for (UINT n = 0; n < count; n++, sector++, buff += 512) {
        if (sd_cmd(17, (uint32_t)sector, 0xFF) != 0) {
            sd_end();
            return RES_ERROR;
        }
        uint8_t tok = 0xFF;
        for (int i = 0; i < 1000; i++) {
            tok = xfer(0xFF);
            if (tok != 0xFF) break;
        }
        if (tok != 0xFE) { sd_end(); return RES_ERROR; }
        spi_read_blocking(bus, 0xFF, buff, 512);
        xfer(0xFF);
        xfer(0xFF);
        sd_end();
    }
    return RES_OK;
}

DRESULT disk_write(BYTE pdrv, const BYTE *buff, LBA_t sector, UINT count) {
    (void)pdrv;
    for (UINT n = 0; n < count; n++, sector++, buff += 512) {
        if (sd_cmd(24, (uint32_t)sector, 0xFF) != 0) {
            sd_end();
            return RES_ERROR;
        }
        xfer(0xFE);
        spi_write_blocking(bus, buff, 512);
        xfer(0xFF);
        xfer(0xFF);
        uint8_t resp = xfer(0xFF);
        sd_end();
        if ((resp & 0x1F) != 0x05) return RES_ERROR;
    }
    return RES_OK;
}

DRESULT disk_ioctl(BYTE pdrv, BYTE cmd, void *buff) {
    (void)pdrv;
    switch (cmd) {
    case CTRL_SYNC:
        return RES_OK;
    case GET_SECTOR_COUNT:
        *(DWORD *)buff = 32768;
        return RES_OK;
    case GET_SECTOR_SIZE:
        *(WORD *)buff = 512;
        return RES_OK;
    case GET_BLOCK_SIZE:
        *(DWORD *)buff = 1;
        return RES_OK;
    default:
        return RES_PARERR;
    }
}

DWORD get_fattime(void) {
    // Fixed deterministic timestamp: 2026-01-01 00:00:00.
    return ((DWORD)(2026 - 1980) << 25) | (1u << 21) | (1u << 16);
}

int main(void) {
    stdio_init_all();
    gpio_init(PIN_CS);
    gpio_set_dir(PIN_CS, GPIO_OUT);
    gpio_put(PIN_CS, 1);
    gpio_set_function(PIN_SCK, GPIO_FUNC_SPI);
    gpio_set_function(PIN_MOSI, GPIO_FUNC_SPI);
    gpio_set_function(PIN_MISO, GPIO_FUNC_SPI);
    spi_init(bus, 4 * 1000 * 1000);
    sleep_ms(50);

    FATFS fs;
    FIL f;
    UINT br = 0, bw = 0;
    FRESULT fr = f_mount(&fs, "", 1);
    printf("sdfat: mount=%d\n", (int)fr);
    if (fr == FR_OK) {
        char readbuf[64] = {0};
        fr = f_open(&f, "/hello.txt", FA_READ);
        printf("sdfat: open hello=%d\n", (int)fr);
        if (fr == FR_OK) {
            fr = f_read(&f, readbuf, sizeof(readbuf) - 1, &br);
            f_close(&f);
            printf("sdfat: read=%d n=%u text=%s\n", (int)fr, (unsigned)br, readbuf);
        }

        fr = f_open(&f, "/fatfs-new.txt", FA_WRITE | FA_CREATE_ALWAYS);
        printf("sdfat: create=%d\n", (int)fr);
        if (fr == FR_OK) {
            const char *msg = "written by fatfs\n";
            fr = f_write(&f, msg, (UINT)strlen(msg), &bw);
            f_close(&f);
            printf("sdfat: write=%d n=%u\n", (int)fr, (unsigned)bw);
        }
        fr = f_open(&f, "/fatfs-new.txt", FA_READ);
        if (fr == FR_OK) {
            memset(readbuf, 0, sizeof(readbuf));
            fr = f_read(&f, readbuf, sizeof(readbuf) - 1, &br);
            f_close(&f);
            printf("sdfat: reread=%d text=%s", (int)fr, readbuf);
        }
        fr = f_unlink("/fatfs-new.txt");
        printf("sdfat: unlink=%d\n", (int)fr);
        printf("sdfat: ok\n");
    }

    while (true) {
        gpio_xor_mask(1u << PIN_LED);
        sleep_ms(500);
    }
}
