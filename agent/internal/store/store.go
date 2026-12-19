// Package store guarda los nodos conocidos en disco, para poder despertar con
// WoL a un nodo que ya no responde (su MAC se aprendio mientras estaba encendido).
package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Relay es un rele que anuncia el ESP32 (solo lectura en el agente).
type Relay struct {
	Name  string `json:"name"`
	Agent string `json:"agent"`
	On    bool   `json:"on"`
}

// Node es un nodo conocido (agente o ESP32).
type Node struct {
	ID       string    `json:"id"`
	Role     string    `json:"role"` // "agent" | "controller"
	IP       string    `json:"ip"`
	Port     int       `json:"port"`
	MAC      string    `json:"mac,omitempty"`
	Model    string    `json:"model,omitempty"`
	OS       string    `json:"os,omitempty"`
	Actions  []string  `json:"actions,omitempty"`
	Signed   bool      `json:"signed_api"`    // habla la API firmada /v1 (agente Go)
	WoL      string    `json:"wol,omitempty"` // on | off | unsupported | unknown (lo anuncia el propio nodo)
	Relays   []Relay   `json:"relays,omitempty"`
	LastSeen time.Time `json:"last_seen"`
}

type Store struct {
	path  string
	mu    sync.Mutex
	nodes map[string]Node
	dirty bool
}

// Open carga el archivo si existe. path vacio = solo en memoria.
func Open(path string) (*Store, error) {
	s := &Store{path: path, nodes: map[string]Node{}}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Node
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	for _, n := range list {
		s.nodes[n.ID] = n
	}
	return s, nil
}

// Upsert guarda o actualiza un nodo. Conserva la MAC aprendida si la nueva viene vacia.
func (s *Store) Upsert(n Node) (isNew bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.nodes[n.ID]
	if ok && n.MAC == "" {
		n.MAC = old.MAC
	}
	if ok && n.WoL == "" {
		n.WoL = old.WoL
	}
	s.nodes[n.ID] = n
	s.dirty = true
	return !ok
}

func (s *Store) Get(id string) (Node, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	return n, ok
}

func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.nodes[id]
	delete(s.nodes, id)
	s.dirty = s.dirty || ok
	return ok
}

// List devuelve los nodos ordenados: ESP32 primero, luego por id.
func (s *Store) List() []Node {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Node, 0, len(s.nodes))
	for _, n := range s.nodes {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Role == "controller") != (out[j].Role == "controller") {
			return out[i].Role == "controller"
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Flush escribe a disco si hubo cambios (escritura atomica, 0600).
func (s *Store) Flush() error {
	s.mu.Lock()
	if !s.dirty || s.path == "" {
		s.mu.Unlock()
		return nil
	}
	list := make([]Node, 0, len(s.nodes))
	for _, n := range s.nodes {
		list = append(list, n)
	}
	s.dirty = false
	s.mu.Unlock()

	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".nodes-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}
