// RP2350-Touch-LCD-4 demo: ST7701 RGB panel plus GT911 touch.
//
// The panel has no GRAM in RGB mode, so the frame is streamed from SRAM
// by DMA into a PIO state machine (see rgb.pio) while DE/PCLK pace it.
// The controller is configured over the bit-banged 9-bit init link on
// GP2/GP3/GP18 that it shares with the CAN controller's SPI0. Touch is
// polled over I2C1; a press draws a marker at the reported point.
//
// Console is USB CDC. Pin numbers are the board schematic's; several are
// above GP29, so this demo is for the RP2350B (QFN-80) boards even though
// the tree builds with the pico2 board header.

#include <stdio.h>
#include <string.h>

#include "hardware/clocks.h"
#include "hardware/dma.h"
#include "hardware/gpio.h"
#include "hardware/i2c.h"
#include "hardware/pio.h"
#include "hardware/pwm.h"
#include "pico/stdlib.h"

#include "rgb.pio.h"

#define LCD_W 480
#define LCD_H 480
#define LCD_PCLK_HZ (16 * 1000 * 1000)

#define PIN_LCD_SCK 2
#define PIN_LCD_SDA 3
#define PIN_LCD_CS 18
#define PIN_LCD_RST 19
#define PIN_LCD_DE 20
#define PIN_LCD_VSYNC 21
#define PIN_LCD_HSYNC 22
#define PIN_LCD_PCLK 23
#define PIN_LCD_DATA0 24
#define PIN_LCD_BL 40

#define PIN_TOUCH_RST 16
#define PIN_TOUCH_INT 17
#define PIN_I2C_SDA 6
#define PIN_I2C_SCL 7
#define GT911_ADDR 0x5D

static uint16_t fb[LCD_W * LCD_H];
static int rgb_dma_chan;
static volatile bool touch_pending;

static uint16_t rgb565(uint8_t r, uint8_t g, uint8_t b) {
    return (uint16_t)((r >> 3) << 11) | (uint16_t)((g >> 2) << 5) | (b >> 3);
}

// --- ST7701 init over the 9-bit GPIO link ---------------------------------

typedef struct {
    uint8_t reg;
    uint8_t data[16];
    uint8_t len;
    uint16_t delay_ms;
} lcd_cmd_t;

// Panel init sequence (register values from the ST7701S datasheet/BSP).
static const lcd_cmd_t lcd_init_cmds[] = {
    {0xFF, {0x77, 0x01, 0x00, 0x00, 0x10}, 5, 0},
    {0xC0, {0x3B, 0x00}, 2, 0},
    {0xC1, {0x0D, 0x02}, 2, 0},
    {0xC2, {0x31, 0x05}, 2, 0},
    {0xCD, {0x08}, 1, 0},
    {0xB0, {0x00, 0x11, 0x18, 0x0E, 0x11, 0x06, 0x07, 0x08, 0x07, 0x22, 0x04, 0x12, 0x0F, 0xAA, 0x31, 0x18}, 16, 0},
    {0xB1, {0x00, 0x11, 0x19, 0x0E, 0x12, 0x07, 0x08, 0x08, 0x08, 0x22, 0x04, 0x11, 0x11, 0xA9, 0x32, 0x18}, 16, 0},
    {0xFF, {0x77, 0x01, 0x00, 0x00, 0x11}, 5, 0},
    {0xB0, {0x60}, 1, 0},
    {0xB1, {0x32}, 1, 0},
    {0xB2, {0x07}, 1, 0},
    {0xB3, {0x80}, 1, 0},
    {0xB5, {0x49}, 1, 0},
    {0xB7, {0x85}, 1, 0},
    {0xB8, {0x21}, 1, 0},
    {0xC1, {0x78}, 1, 0},
    {0xC2, {0x78}, 1, 0},
    {0xE0, {0x00, 0x1B, 0x02}, 3, 0},
    {0xE1, {0x08, 0xA0, 0x00, 0x00, 0x07, 0xA0, 0x00, 0x00, 0x00, 0x44, 0x44}, 11, 0},
    {0xE2, {0x11, 0x11, 0x44, 0x44, 0xED, 0xA0, 0x00, 0x00, 0xEC, 0xA0, 0x00, 0x00}, 12, 0},
    {0xE3, {0x00, 0x00, 0x11, 0x11}, 4, 0},
    {0xE4, {0x44, 0x44}, 2, 0},
    {0xE5, {0x0A, 0xE9, 0xD8, 0xA0, 0x0C, 0xEB, 0xD8, 0xA0, 0x0E, 0xED, 0xD8, 0xA0, 0x10, 0xEF, 0xD8, 0xA0}, 16, 0},
    {0xE6, {0x00, 0x00, 0x11, 0x11}, 4, 0},
    {0xE7, {0x44, 0x44}, 2, 0},
    {0xE8, {0x09, 0xE8, 0xD8, 0xA0, 0x0B, 0xEA, 0xD8, 0xA0, 0x0D, 0xEC, 0xD8, 0xA0, 0x0F, 0xEE, 0xD8, 0xA0}, 16, 0},
    {0xEB, {0x02, 0x00, 0xE4, 0xE4, 0x88, 0x00, 0x40}, 7, 0},
    {0xEC, {0x3C, 0x00}, 2, 0},
    {0xED, {0xAB, 0x89, 0x76, 0x54, 0x02, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x20, 0x45, 0x67}, 16, 0},
    {0xFF, {0x77, 0x01, 0x00, 0x00, 0x13}, 5, 0},
    {0xE5, {0xE4}, 1, 0},
    {0xFF, {0x77, 0x01, 0x00, 0x00, 0x00}, 5, 0},
    {0x21, {0}, 0, 0},        // IPS mode
    {0x3A, {0x60}, 1, 0},     // COLMOD: 18-bit RGB (R0/B0 unwired on this panel)
    {0x11, {0}, 0, 120},      // SLPOUT
    {0x29, {0}, 0, 120},      // DISPON
};

static void lcd_link_put(uint16_t v) {
    // Nine bits MSB first; bit 8 is D/C.
    for (int i = 8; i >= 0; i--) {
        gpio_put(PIN_LCD_SDA, (v >> i) & 1);
        gpio_put(PIN_LCD_SCK, 1);
        sleep_us(100);
        gpio_put(PIN_LCD_SCK, 0);
        sleep_us(100);
    }
}

static void lcd_cmd(const lcd_cmd_t *c) {
    gpio_put(PIN_LCD_CS, 0);
    lcd_link_put(c->reg);
    for (int i = 0; i < c->len; i++) {
        lcd_link_put(0x100 | c->data[i]);
    }
    gpio_put(PIN_LCD_CS, 1);
    if (c->delay_ms) {
        sleep_ms(c->delay_ms);
    }
}

static void lcd_init(void) {
    gpio_init(PIN_LCD_CS);
    gpio_init(PIN_LCD_SCK);
    gpio_init(PIN_LCD_SDA);
    gpio_init(PIN_LCD_RST);
    gpio_set_dir(PIN_LCD_CS, GPIO_OUT);
    gpio_set_dir(PIN_LCD_SCK, GPIO_OUT);
    gpio_set_dir(PIN_LCD_SDA, GPIO_OUT);
    gpio_set_dir(PIN_LCD_RST, GPIO_OUT);
    gpio_put(PIN_LCD_CS, 1);

    // Hardware reset pulse.
    gpio_put(PIN_LCD_RST, 1);
    sleep_ms(20);
    gpio_put(PIN_LCD_RST, 0);
    sleep_ms(20);
    gpio_put(PIN_LCD_RST, 1);
    sleep_ms(200);

    for (size_t i = 0; i < sizeof(lcd_init_cmds) / sizeof(lcd_init_cmds[0]); i++) {
        lcd_cmd(&lcd_init_cmds[i]);
    }
}

static void backlight_init(void) {
    // GP40 PWM at 5 kHz. The LED driver dims through its FB pin, so the
    // compare is inverted: 0% duty here is full brightness on the panel.
    float sys = (float)clock_get_hz(clk_sys);
    gpio_set_function(PIN_LCD_BL, GPIO_FUNC_PWM);
    uint slice = pwm_gpio_to_slice_num(PIN_LCD_BL);
    uint chan = pwm_gpio_to_channel(PIN_LCD_BL);
    pwm_set_clkdiv(slice, sys / (5000.0f * 1000.0f));
    pwm_set_wrap(slice, 1000);
    pwm_set_chan_level(slice, chan, 0);
    pwm_set_enabled(slice, true);
}

// --- RGB PIO streaming ------------------------------------------------------

void __no_inline_not_in_flash_func(rgb_dma_done)(void) {
    dma_channel_set_read_addr(rgb_dma_chan, fb, true);
    dma_hw->ints0 = 1u << rgb_dma_chan;
}

static void rgb_pio_init(uint *hsync_sm, uint *vsync_sm, uint *de_sm, uint *rgb_sm) {
    const float pclk_div = (float)clock_get_hz(clk_sys) / ((float)LCD_PCLK_HZ * 2.0f);

    // The tree builds with the pico2 (RP2350A) board header, where
    // PICO_PIO_USE_GPIO_BASE defaults to 0 and pio_set_gpio_base() is a
    // no-op. Write the GPIOBASE registers directly (bit 4 selects the
    // 16..47 window) before any program is added, and pass
    // window-relative pin bases to the sm_config helpers below (the
    // pio_gpio_init/pindirs calls keep absolute GPIO numbers).
    pio1_hw->gpiobase = 16;
    pio2_hw->gpiobase = 16;

    uint hsync_off = pio_add_program(pio1, &hsync_program);
    uint vsync_off = pio_add_program(pio1, &vsync_program);
    uint de_off = pio_add_program(pio2, &rgb_de_program);
    uint rgb_off = pio_add_program(pio2, &rgb_program);

    *hsync_sm = pio_claim_unused_sm(pio1, true);
    *vsync_sm = pio_claim_unused_sm(pio1, true);
    *de_sm = pio_claim_unused_sm(pio2, true);
    *rgb_sm = pio_claim_unused_sm(pio2, true);

    // hsync: side-set HSYNC+PCLK (rel 6,7) on PIO1.
    pio_sm_config c = hsync_program_get_default_config(hsync_off);
    sm_config_set_fifo_join(&c, PIO_FIFO_JOIN_TX);
    sm_config_set_sideset_pins(&c, PIN_LCD_HSYNC - 16);
    sm_config_set_clkdiv(&c, pclk_div);
    pio_gpio_init(pio1, PIN_LCD_HSYNC);
    pio_gpio_init(pio1, PIN_LCD_PCLK);
    pio_sm_set_consecutive_pindirs(pio1, *hsync_sm, PIN_LCD_HSYNC - 16, 2, true);
    pio_sm_init(pio1, *hsync_sm, hsync_off, &c);

    // vsync: side-set VSYNC (rel 5) on PIO1, full rate.
    c = vsync_program_get_default_config(vsync_off);
    sm_config_set_fifo_join(&c, PIO_FIFO_JOIN_TX);
    sm_config_set_sideset_pins(&c, PIN_LCD_VSYNC - 16);
    sm_config_set_clkdiv(&c, 1.0f);
    pio_gpio_init(pio1, PIN_LCD_VSYNC);
    pio_sm_set_consecutive_pindirs(pio1, *vsync_sm, PIN_LCD_VSYNC - 16, 1, true);
    pio_sm_init(pio1, *vsync_sm, vsync_off, &c);

    // rgb_de: side-set DE (rel 4) on PIO2.
    c = rgb_de_program_get_default_config(de_off);
    sm_config_set_fifo_join(&c, PIO_FIFO_JOIN_TX);
    sm_config_set_sideset_pins(&c, PIN_LCD_DE - 16);
    sm_config_set_clkdiv(&c, 1.0f);
    pio_gpio_init(pio2, PIN_LCD_DE);
    pio_sm_set_consecutive_pindirs(pio2, *de_sm, PIN_LCD_DE - 16, 1, true);
    pio_sm_init(pio2, *de_sm, de_off, &c);

    // rgb: OUT the sixteen data pins (rel 8..23) on PIO2.
    c = rgb_program_get_default_config(rgb_off);
    sm_config_set_out_pins(&c, PIN_LCD_DATA0 - 16, 16);
    sm_config_set_clkdiv(&c, 1.0f);
    for (int i = 0; i < 16; i++) {
        pio_gpio_init(pio2, PIN_LCD_DATA0 + i);
        gpio_pull_up(PIN_LCD_DATA0 + i);
    }
    pio_sm_set_consecutive_pindirs(pio2, *rgb_sm, PIN_LCD_DATA0 - 16, 16, true);
    pio_sm_init(pio2, *rgb_sm, rgb_off, &c);
}

static void rgb_dma_init(uint rgb_sm) {
    rgb_dma_chan = dma_claim_unused_channel(true);
    dma_channel_config cfg = dma_channel_get_default_config(rgb_dma_chan);
    channel_config_set_transfer_data_size(&cfg, DMA_SIZE_16);
    channel_config_set_read_increment(&cfg, true);
    channel_config_set_write_increment(&cfg, false);
    channel_config_set_dreq(&cfg, pio_get_dreq(pio2, rgb_sm, true));
    dma_channel_configure(rgb_dma_chan, &cfg, &pio2_hw->txf[rgb_sm], fb,
                          LCD_W * LCD_H, false);
    dma_channel_set_irq0_enabled(rgb_dma_chan, true);
    irq_set_exclusive_handler(DMA_IRQ_0, rgb_dma_done);
    irq_set_enabled(DMA_IRQ_0, true);
}

// --- GT911 touch --------------------------------------------------------------

static void gt911_write16(uint16_t reg, uint8_t v) {
    uint8_t buf[3] = {(uint8_t)(reg >> 8), (uint8_t)reg, v};
    i2c_write_blocking(i2c1, GT911_ADDR, buf, 3, false);
}

static void gt911_read16(uint16_t reg, uint8_t *buf, size_t len) {
    uint8_t addr[2] = {(uint8_t)(reg >> 8), (uint8_t)reg};
    i2c_write_blocking(i2c1, GT911_ADDR, addr, 2, true);
    i2c_read_blocking(i2c1, GT911_ADDR, buf, len, false);
}

static void touch_irq_cb(uint gpio, uint32_t events) {
    (void)gpio;
    (void)events;
    touch_pending = true;
}

static bool gt911_init(void) {
    gpio_init(PIN_TOUCH_RST);
    gpio_set_dir(PIN_TOUCH_RST, GPIO_OUT);
    gpio_init(PIN_TOUCH_INT);
    gpio_set_dir(PIN_TOUCH_INT, GPIO_IN);
    gpio_pull_up(PIN_TOUCH_INT);

    gpio_put(PIN_TOUCH_RST, 1);
    sleep_ms(50);
    gpio_put(PIN_TOUCH_RST, 0);
    sleep_ms(50);
    gpio_put(PIN_TOUCH_RST, 1);
    sleep_ms(250);

    char id[4] = {0};
    gt911_read16(0x8140, (uint8_t *)id, 4);
    gpio_set_irq_enabled_with_callback(PIN_TOUCH_INT, GPIO_IRQ_EDGE_FALL, true, touch_irq_cb);
    return strstr(id, "911") != NULL;
}

// --- main ---------------------------------------------------------------------

static void fill_pattern(void) {
    for (int y = 0; y < LCD_H; y++) {
        for (int x = 0; x < LCD_W; x++) {
            uint16_t px = rgb565((uint8_t)(x * 255 / (LCD_W - 1)),
                                 (uint8_t)(y * 255 / (LCD_H - 1)),
                                 (uint8_t)(((x / 40) + (y / 40)) & 1 ? 180 : 60));
            if (x < 4 || y < 4 || x >= LCD_W - 4 || y >= LCD_H - 4) {
                px = 0xFFFF;
            }
            fb[y * LCD_W + x] = px;
        }
    }
}

#define MARKER 14
static uint16_t marker_saved[MARKER * MARKER];
static int marker_x = -1, marker_y = -1;

static void draw_marker(int x, int y) {
    if (marker_x >= 0) {
        for (int j = 0; j < MARKER; j++) {
            memcpy(&fb[(marker_y + j) * LCD_W + marker_x],
                   &marker_saved[j * MARKER], MARKER * sizeof(uint16_t));
        }
    }
    x = x > LCD_W - MARKER ? LCD_W - MARKER : x;
    y = y > LCD_H - MARKER ? LCD_H - MARKER : y;
    for (int j = 0; j < MARKER; j++) {
        memcpy(&marker_saved[j * MARKER], &fb[(y + j) * LCD_W + x],
               MARKER * sizeof(uint16_t));
        for (int i = 0; i < MARKER; i++) {
            fb[(y + j) * LCD_W + x + i] = 0xF800;
        }
    }
    marker_x = x;
    marker_y = y;
}

int main(void) {
    stdio_init_all();
    set_sys_clock_khz(240000, true);
    clock_configure(clk_peri, 0, CLOCKS_CLK_PERI_CTRL_AUXSRC_VALUE_CLKSRC_PLL_SYS,
                    240000000, 240000000);

    lcd_init();
    backlight_init();

    fill_pattern();

    uint hsync_sm, vsync_sm, de_sm, rgb_sm;
    rgb_pio_init(&hsync_sm, &vsync_sm, &de_sm, &rgb_sm);
    rgb_dma_init(rgb_sm);

    pio_sm_put_blocking(pio1, hsync_sm, LCD_W - 1);
    pio_sm_put_blocking(pio1, vsync_sm, LCD_H - 1);
    pio_sm_put_blocking(pio2, de_sm, LCD_H - 1);
    pio_sm_put_blocking(pio2, rgb_sm, LCD_W - 1);
    pio_enable_sm_mask_in_sync(pio2, (1u << de_sm) | (1u << rgb_sm));
    pio_enable_sm_mask_in_sync(pio1, (1u << hsync_sm) | (1u << vsync_sm));
    rgb_dma_done();

    i2c_init(i2c1, 400000);
    gpio_set_function(PIN_I2C_SDA, GPIO_FUNC_I2C);
    gpio_set_function(PIN_I2C_SCL, GPIO_FUNC_I2C);
    gpio_pull_up(PIN_I2C_SDA);
    gpio_pull_up(PIN_I2C_SCL);
    bool touch_ok = gt911_init();

    printf("lcd4 ready\n");
    if (!touch_ok) {
        printf("lcd4 gt911 missing\n");
    }

    while (true) {
        if (touch_ok && touch_pending) {
            touch_pending = false;
            uint8_t status;
            gt911_read16(0x814E, &status, 1);
            gt911_write16(0x814E, 0x00);
            if (status & 0x80) {
                int n = status & 0x0F;
                if (n > 5) n = 5;
                if (n > 0) {
                    uint8_t buf[8 * 5];
                    gt911_read16(0x814F, buf, (size_t)n * 8);
                    int x = buf[1] | (buf[2] << 8);
                    int y = buf[3] | (buf[4] << 8);
                    draw_marker(x, y);
                    printf("lcd4 touch x=%d y=%d\n", x, y);
                }
            }
        }
        sleep_ms(10);
    }
}
