package radio

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/warthog618/go-gpiocdev"
	"golang.org/x/sys/unix"
)

// Hardware is what this package needs of the board.
type Hardware interface {
	Read(reg byte) (byte, error)
	Write(reg, value byte) error
	Reset() error
	Switch(tx bool) error               // antenna to the transmitter or the receiver
	Attenuate(n int, halfDB byte) error // attenuator 1 or 2
}

// Lines on /dev/gpiochip0 (liblinht-ctrl.h).
const (
	gpioChip   = "/dev/gpiochip0"
	lineSwitch = 15 // high: receive, low: transmit
	lineReset  = 22
	lineData   = 6 // both attenuators, PE4312
	lineClock  = 7
	lineLatch1 = 12
	lineLatch2 = 13

	spiDevice = "/dev/spidev0.0"
	spiSpeed  = 500000
)

// Board is the hardware of the radio. Each access opens and closes its
// device, as the radio programs do: none of them blocks another.
type Board struct {
	mu sync.Mutex
}

// struct spi_ioc_transfer of linux/spi/spidev.h
type spiTransfer struct {
	txBuf, rxBuf   uint64
	len, speedHz   uint32
	delayUsecs     uint16
	bitsPerWord    uint8
	csChange       uint8
	txNbits        uint8
	rxNbits        uint8
	wordDelayUsecs uint8
	pad            uint8
}

const (
	spiMessage1 = 0x40206b00 // SPI_IOC_MESSAGE(1)
	spiReadMode = 0x80016b01 // SPI_IOC_RD_MODE
)

// spi sends two bytes and returns the second one that came back.
func (b *Board) spi(first, second byte) (byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f, err := os.OpenFile(spiDevice, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	// The mode belongs to the device, not to this open file. It is checked
	// and not set, so that nothing changes for the program that uses the chip.
	var mode byte
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), spiReadMode, uintptr(unsafe.Pointer(&mode))); errno != 0 {
		return 0, fmt.Errorf("%s: %w", spiDevice, errno)
	}
	if mode&3 != 0 {
		return 0, fmt.Errorf("%s is in SPI mode %d, not 0", spiDevice, mode&3)
	}
	tx, rx := &[2]byte{first, second}, &[2]byte{}
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(tx)
	pin.Pin(rx)
	t := &spiTransfer{
		txBuf: uint64(uintptr(unsafe.Pointer(tx))), rxBuf: uint64(uintptr(unsafe.Pointer(rx))),
		len: 2, speedHz: spiSpeed, bitsPerWord: 8,
	}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), spiMessage1, uintptr(unsafe.Pointer(t))); errno != 0 {
		return 0, fmt.Errorf("%s: %w", spiDevice, errno)
	}
	return rx[1], nil
}

// Read reads a register of the SX1255.
func (b *Board) Read(reg byte) (byte, error) { return b.spi(reg&0x7f, 0) }

// Write writes a register of the SX1255.
func (b *Board) Write(reg, value byte) error {
	_, err := b.spi(reg|0x80, value)
	return err
}

func (b *Board) output(line, value int) (*gpiocdev.Line, error) {
	l, err := gpiocdev.RequestLine(gpioChip, line, gpiocdev.AsOutput(value), gpiocdev.WithConsumer("linht-web"))
	if errors.Is(err, unix.EBUSY) {
		return nil, errors.New("another program uses the radio's control lines")
	}
	return l, err
}

// Reset resets the SX1255: high for 100 us, then 5 ms to start.
func (b *Board) Reset() error {
	l, err := b.output(lineReset, 1)
	if err != nil {
		return err
	}
	defer l.Close()
	time.Sleep(100 * time.Microsecond)
	if err := l.SetValue(0); err != nil {
		return err
	}
	time.Sleep(5 * time.Millisecond)
	return nil
}

// Switch connects the antenna. The line keeps its level when it is released.
func (b *Board) Switch(tx bool) error {
	value := 1
	if tx {
		value = 0
	}
	l, err := b.output(lineSwitch, value)
	if err != nil {
		return err
	}
	return l.Close()
}

// Attenuate shifts the value into a PE4312, highest bit first, and latches it.
func (b *Board) Attenuate(n int, halfDB byte) error {
	latch := lineLatch1
	if n == 2 {
		latch = lineLatch2
	}
	l, err := gpiocdev.RequestLines(gpioChip, []int{lineData, lineClock, latch},
		gpiocdev.AsOutput(0, 0, 0), gpiocdev.WithConsumer("linht-web"))
	if errors.Is(err, unix.EBUSY) {
		return errors.New("another program uses the attenuators")
	} else if err != nil {
		return err
	}
	defer l.Close()
	set := func(data, clock, latch int) {
		if err == nil {
			err = l.SetValues([]int{data, clock, latch})
			time.Sleep(time.Microsecond)
		}
	}
	for bit := 5; bit >= 0; bit-- {
		d := int(halfDB>>bit) & 1
		set(d, 0, 0)
		set(d, 1, 0)
		set(d, 0, 0)
	}
	set(0, 0, 0)
	set(0, 0, 1)
	set(0, 0, 0)
	return err
}

// Fake stands in for the board on a computer.
type Fake struct {
	mu   sync.Mutex
	regs [20]byte
}

// NewFake returns a chip as the radio's menu sets it up.
func NewFake() *Fake {
	return &Fake{regs: [20]byte{0x03, 0xD8, 0xBC, 0xCD, 0xD8, 0xBC, 0xCD, 0x11, 0x3C, 0x24, 0x30, 0x05,
		0x38, 0xAB, 0x06, 0x00, 0x02, 0x06, 0x00, 0x20}}
}

// Read reads a register.
func (f *Fake) Read(reg byte) (byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if reg == regStat { // the PLLs lock at once
		return 4 | f.regs[regMode]&modeRX | f.regs[regMode]&modeTX>>2, nil
	}
	return f.regs[reg], nil
}

// Write writes a register.
func (f *Fake) Write(reg, value byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if reg != regVersion && reg != regStat {
		f.regs[reg] = value
	}
	return nil
}

// Reset resets the chip.
func (f *Fake) Reset() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.regs = [20]byte{0x01, 0xC0, 0xE3, 0x8E, 0xC0, 0xE3, 0x8E, 0x11, 0x2E, 0x24, 0x60, 0x02, 0x3F, 0xF5, 0x06, 0, 0x02}
	return nil
}

// Switch does nothing.
func (f *Fake) Switch(bool) error { return nil }

// Attenuate does nothing.
func (f *Fake) Attenuate(int, byte) error { return nil }
