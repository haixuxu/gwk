package relay

import (
	"io"
	"sync"
)

// Relay 在两个 ReadWriteCloser 之间双向中继数据，任一方向出错或结束都会返回。
func Relay(left, right io.ReadWriteCloser) error {
	var err, err1 error
	wg := sync.WaitGroup{}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err1 = io.Copy(right, left)
		// 主动关闭另一侧的读取，避免一端结束后另一端 io.Copy 永久阻塞
		left.Close()
		right.Close()
	}()
	_, err = io.Copy(left, right)
	left.Close()
	right.Close()
	wg.Wait()

	if err != nil {
		return err
	}
	return err1
}
