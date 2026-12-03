package middleware

import core "github.com/FlyTOmeLight/server-go/pkg"

// MultipartCleanup removes parsed multipart temporary files after handlers return.
func MultipartCleanup() core.HandlerFunc {
	return func(c *core.Context) {
		defer func() {
			if c.Request != nil && c.Request.MultipartForm != nil {
				_ = c.Request.MultipartForm.RemoveAll()
			}
		}()
		c.Next()
	}
}
