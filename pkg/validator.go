package pkg

import (
	"time"

	valid "github.com/asaskevich/govalidator"
)

func NewRequestValidator() {
	valid.TagMap["timestamp"] = valid.Validator(func(str string) bool {
		_, err := time.Parse("2006-01-02 15:04:05", str)

		return err == nil
	})

}
