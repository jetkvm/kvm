package wireguard

import "fmt"

func (m *Manager) Replace(previous, next Config) error {
	err := m.Apply(next)
	if err == nil {
		return nil
	}
	if restoreErr := m.Apply(previous); restoreErr != nil {
		return fmt.Errorf("%w; the previous tunnel could not be restored: %v", err, restoreErr)
	}
	return err
}
