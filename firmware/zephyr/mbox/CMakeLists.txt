# Zephyr inter-processor mailbox probe for the RP2350 SIO FIFO.
cmake_minimum_required(VERSION 3.20.0)
find_package(Zephyr REQUIRED HINTS $ENV{ZEPHYR_BASE})
project(rp2350sim_mbox_probe)

target_sources(app PRIVATE src/main.c)
