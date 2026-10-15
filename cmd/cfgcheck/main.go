package main

import (
	"fmt"
	"os"

	"graph1c/internal/cfgdump"
)

func main() {
	конфиг, err := cfgdump.Load(`C:\Users\Пользователь\Desktop\В работе\1С_Конфигурация_УТ10Монарх`)
	if err != nil {
		fmt.Println("ошибка:", err)
		os.Exit(1)
	}
	сколько := 0
	сТипом := 0
	for _, о := range конфиг.Objects {
		сколько += len(о.Attributes)
		for _, ч := range о.Attributes {
			if ч.Type != "" {
				сТипом++
				if сТипом <= 10 {
					fmt.Printf("%s.%s [%s] Type=%q\n", о.Kind, о.Name, ч.Name, ч.Type)
				}
			}
		}
	}
	fmt.Printf("\nвсего атрибутов: %d, с типом: %d\n", сколько, сТипом)
}
