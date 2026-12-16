# Videos

These videos were generated with AI to present `rp2350sim`'s features in
situation. They are narrated tours of real firmware running in the emulator;
the production and voice are AI-generated. A new episode is added when a batch
of features lands, so check the [release notes](release.md) for the latest
state.

## RP2350 simulator introduction

[![RP2350 simulator introduction](https://img.youtube.com/vi/I7zEjE-_OwE/hqdefault.jpg)](https://youtu.be/I7zEjE-_OwE)

[Watch on YouTube](https://youtu.be/I7zEjE-_OwE) — presents the project, the
Cortex-M33 interpreter, TinyGo and Pico SDK C firmware, the board picker and
the emulator's main interfaces.

## Update #2

[![rp2350sim update #2](https://img.youtube.com/vi/eK1jk6_oSMQ/hqdefault.jpg)](https://youtu.be/eK1jk6_oSMQ)

[Watch on YouTube](https://youtu.be/eK1jk6_oSMQ) — the second feature tour:
the GDB server, audio capture, USB and UART MIDI, scope triggers and
measurements, VCD export, TinyUSB CDC, the RP2350B package, TRNG and SHA-256,
the always-on timer, HSTX DVI output and A/B flash partitions.

## Update #3

[![rp2350sim update #3](https://img.youtube.com/vi/k7zoa2F7Xg8/hqdefault.jpg)](https://youtu.be/k7zoa2F7Xg8)

[Watch on YouTube](https://youtu.be/k7zoa2F7Xg8) — the third feature tour:
preemptive RTOS support and Zephyr, interactive board controls and BOOTSEL, the
card GPIO view, built-in I2C/SPI device presets and live reload, plus the
decoder and peripheral fidelity fixes.

## Update #4

[![rp2350sim update #4](https://img.youtube.com/vi/2-QTgrp61pM/hqdefault.jpg)](https://youtu.be/2-QTgrp61pM)

[Watch on YouTube](https://youtu.be/2-QTgrp61pM) — the fourth feature tour:
USB HID, the scope FFT and 10–90% rise/fall measurements, the virtual BOOTSEL
drive, hang detection with DWARF and SVD explanations, the paced ADC and
generated signal sources, the shared instruction predecode cache, and profiling
with exact coverage, LCOV export and the Profile tab.

## What's New #5

[![rp2350sim what's new #5](https://img.youtube.com/vi/kpmdgwViQb4/hqdefault.jpg)](https://youtu.be/kpmdgwViQb4)

[Watch on YouTube](https://youtu.be/kpmdgwViQb4) — the fifth feature tour:
timed 1-Wire, DHT and HC-SR04 devices, a deterministic NMEA GPS source, an
MCP2515 CAN controller, per-core ITM/DWT trace, the GPS/CAN/Trace tabs and the
pico2-lcd-lab LCD dashboard. The dedicated device-plugin video is linked from
the episode.

## What's New #6

[![rp2350sim what's new #6](https://img.youtube.com/vi/vr-0c5htsuM/hqdefault.jpg)](https://youtu.be/vr-0c5htsuM)

[Watch on YouTube](https://youtu.be/vr-0c5htsuM) — the sixth feature tour: the
Pico 2 W's CYW43439 modelled at the gSPI pins with the stock TinyGo driver, a
virtual access point with DHCP, DNS and NTP, a gVisor userland TCP/IP stack
with NAT (exercised with NTP, MQTT and TLS), Bluetooth HCI over the shared bus,
the Wi-Fi clock demo, the PIO fidelity work, and the Wi-Fi/UART tabs.

## From flags to scenarios

[![rp2350sim from flags to scenarios](https://img.youtube.com/vi/IS0fc9i3D40/hqdefault.jpg)](https://youtu.be/IS0fc9i3D40)

[Watch on YouTube](https://youtu.be/IS0fc9i3D40) — a developer workflow from
scratch to CI: start with one CLI command and device flags, promote the wiring
to a single board file shared by the CLI and the UI, then derive healthy,
low-battery and missing-gauge fixtures with YAML anchors and run them as a CI
matrix. Real TinyGo firmware drives the LCD, I2C fuel gauge, microSD and
CYW43439, and the same image runs in flag mode, board mode and the UI. The
written guide is [workflow_guide.md](workflow_guide.md).

## What's New #8

[![rp2350sim what's new #8](https://img.youtube.com/vi/2P8viVVBcyw/hqdefault.jpg)](https://youtu.be/2P8viVVBcyw)

[Watch on YouTube](https://youtu.be/2P8viVVBcyw) — the eighth feature tour:
scripted automation in `boards.yaml`, the virtual-time scenario runner and the
UI recorder, the shared CLI/UI/MCP machine, the 49-tool MCP server over stdio
and HTTP, an rp9ux touch tutorial driven by a scenario, and a real LLM agent
debugging firmware through MCP.

## What's New #9

[![rp2350sim what's new #9](https://img.youtube.com/vi/43uz8S2nUOw/hqdefault.jpg)](https://youtu.be/43uz8S2nUOw)

[Watch on YouTube](https://youtu.be/43uz8S2nUOw) — the ninth feature tour:
Doom on the Touch-LCD-2 and real-hardware bench testing, the LCD-4 /
Touch-LCD-4 boards with ST7701 RGB and GT911, fused-scanline streaming speed,
PCM5102A I2S audio, the nRF24L01+ radio, FAT16/FAT32 SD cards, USB MSC and
CDC-NCM/ECM, real picobin partition metadata with Try-Before-You-Buy A/B OTA
rollback, configurable flash sizing, low-power sleep/dormant/Pstate modes,
Bluetooth LE links and LESC pairing, and PIO/DMA/PWM fidelity work.
