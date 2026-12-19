package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Config son las opciones de "run" guardadas por "install". Clave = nombre de la
// opcion sin "--"; valor = string, o lista de strings para las repetibles.
//
//	{"node-id": "mac-mini", "actions": "suspend", "lan-cidr": ["10.8.0.0/24"]}
type Config map[string]any

// installOnly son opciones de install que no se guardan ni las entiende run.
var installOnly = map[string]bool{"token-from": true, "rotate-token": true, "reset-options": true, "config": true}

func loadConfig(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: JSON invalido: %w", path, err)
	}
	if c == nil {
		c = Config{}
	}
	return c, nil
}

func saveConfig(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path) // Windows: Rename no reemplaza
		return os.Rename(tmp, path)
	}
	return nil
}

func configValues(name string, v any) ([]string, error) {
	switch x := v.(type) {
	case string:
		return []string{x}, nil
	case bool:
		return []string{fmt.Sprint(x)}, nil
	case float64:
		return []string{fmt.Sprint(x)}, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("opcion %q: la lista solo admite textos", name)
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, fmt.Errorf("opcion %q: tipo no soportado", name)
}

// applyConfig aplica c a fs, salvo las opciones ya dadas en la linea de comandos
// (esas mandan). Falla con opciones desconocidas o valores invalidos.
func applyConfig(fs *flag.FlagSet, c Config, given map[string]bool) error {
	for _, name := range sortedKeys(c) {
		if installOnly[name] || fs.Lookup(name) == nil {
			return fmt.Errorf("opcion desconocida en la configuracion: %q", name)
		}
		if given[name] {
			continue
		}
		vals, err := configValues(name, c[name])
		if err != nil {
			return err
		}
		for _, v := range vals {
			if err := fs.Set(name, v); err != nil {
				return fmt.Errorf("opcion %q = %q: %w", name, v, err)
			}
		}
	}
	return nil
}

// mergeConfig devuelve old con las opciones dadas en fs encima. Las repetibles
// dadas reemplazan la lista anterior completa.
func mergeConfig(old Config, fs *flag.FlagSet) Config {
	out := Config{}
	for k, v := range old {
		out[k] = v
	}
	fs.Visit(func(f *flag.Flag) {
		if installOnly[f.Name] {
			return
		}
		if mf, ok := f.Value.(*multiFlag); ok {
			list := make([]any, 0, len(*mf))
			for _, v := range *mf {
				list = append(list, v)
			}
			out[f.Name] = list
			return
		}
		out[f.Name] = f.Value.String()
	})
	return out
}

func visited(fs *flag.FlagSet) map[string]bool {
	m := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { m[f.Name] = true })
	return m
}

func sortedKeys(c Config) []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// describe resume la configuracion para mostrarla al instalar.
func describe(c Config) string {
	if len(c) == 0 {
		return "(valores por defecto)"
	}
	var parts []string
	for _, k := range sortedKeys(c) {
		vals, _ := configValues(k, c[k])
		for _, v := range vals {
			parts = append(parts, "--"+k+"="+v)
		}
	}
	return strings.Join(parts, " ")
}
