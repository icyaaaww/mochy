package oldsys

import (
	"bufio"
	"net"
	"testing"
	"time"
)

func TestProxyOfflineCutsAndRefuses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					c.Write([]byte(sc.Text() + "\n"))
				}
			}()
		}
	}()
	p, err := newProxy(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	echo := func(c net.Conn) error {
		c.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.Write([]byte("ping\n")); err != nil {
			return err
		}
		_, err := bufio.NewReader(c).ReadString('\n')
		return err
	}
	c, err := net.Dial("tcp", p.addr())
	if err != nil || echo(c) != nil {
		t.Fatalf("online: %v", err)
	}
	p.offline()
	if echo(c) == nil {
		t.Fatal("a connection survived offline")
	}
	c2, err := net.Dial("tcp", p.addr())
	if err == nil && echo(c2) == nil {
		t.Fatal("a new connection got through while offline")
	}
	p.online()
	c3, err := net.Dial("tcp", p.addr())
	if err != nil || echo(c3) != nil {
		t.Fatalf("online again: %v", err)
	}
}
