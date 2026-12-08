package settingsview

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
)

// Defaults are the Daemon's Session Defaults as the app last read them.
// Settings and the page that starts a Session share one, so that a change
// saved in one shows in the other.
type Defaults struct {
	Controller *controller.Controller
	// Ctx ends the reads and saves; context.Background when nil.
	Ctx context.Context
	// Update, optional, runs fn on the UI thread; it is called from any
	// goroutine. Views using Subscribe receive updates on the UI thread
	// automatically via kit.OnEvent.
	Update func(fn func())

	mu     sync.Mutex
	view   *defaults.View
	readAt time.Time
	// saves counts the saves started and saving those not yet answered: a
	// read that crosses a save answers with the defaults before it.
	saves, saving int
	nextSub       int
	listeners     map[int]func()
}

func (d *Defaults) ctx() context.Context {
	if d.Ctx == nil {
		return context.Background()
	}
	return d.Ctx
}

func (d *Defaults) runUpdate(fn func()) {
	if d.Update != nil {
		d.Update(fn)
		return
	}
	if fn != nil {
		fn()
	}
}

// OnChange calls fn whenever the cached defaults change, a reload is requested,
// or a save finishes. The returned function removes the listener.
func (d *Defaults) OnChange(fn func()) func() {
	d.mu.Lock()
	if d.listeners == nil {
		d.listeners = map[int]func(){}
	}
	id := d.nextSub
	d.nextSub++
	d.listeners[id] = fn
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		delete(d.listeners, id)
		d.mu.Unlock()
	}
}

func (d *Defaults) notify() {
	d.mu.Lock()
	fns := make([]func(), 0, len(d.listeners))
	for _, fn := range d.listeners {
		fns = append(fns, fn)
	}
	d.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// Subscribe returns a reactive signal holding the latest defaults, refreshed
// automatically as reads, saves, reloads and Daemon connections complete, and
// unsubscribed when the owning component unmounts.
func (d *Defaults) Subscribe() *ui.Signal[*defaults.View] {
	if d == nil {
		return ui.NewSignal[*defaults.View](nil)
	}
	sig := kit.Subscribe(d.Get, d.OnChange, func(a, b *defaults.View) bool { return a == b })
	if d.Controller != nil {
		kit.OnEvent(func(notify func()) func() {
			return d.Controller.Subscribe(func(e controller.Event) {
				if _, ok := e.(controller.StatusChanged); ok && d.Controller.Status().Connected {
					notify()
				}
			})
		}, func() {
			sig.Set(d.Get())
		})
	}
	return sig
}

// Get is the defaults read last, nil until the first read answers. It reads
// them again a minute after they were, and notifies listeners once they come.
func (d *Defaults) Get() *defaults.View {
	d.mu.Lock()
	defer d.mu.Unlock()
	// Before the connection is up the Daemon would refuse the request.
	if time.Since(d.readAt) > time.Minute && d.Controller != nil && d.Controller.Status().Connected {
		d.readAt = time.Now()
		saves := d.saves
		failed := func() {
			d.mu.Lock()
			d.readAt = time.Now().Add(5*time.Second - time.Minute)
			d.mu.Unlock()
			go func() {
				select {
				case <-time.After(5 * time.Second):
					d.notify()
				case <-d.ctx().Done():
				}
			}()
		}
		go func() {
			cl, err := d.Controller.Client()
			if err != nil {
				failed()
				return
			}
			res, err := cl.GetDefaultSettings(d.ctx(), protocol.GetDefaultSettingsParams{})
			if err != nil {
				failed()
				return
			}
			var raw map[string]any
			b, _ := json.Marshal(res)
			_ = json.Unmarshal(b, &raw)
			view := defaults.ToSessionDefaults(raw)
			d.mu.Lock()
			if d.saves == saves && d.saving == 0 {
				d.view = &view
			}
			d.mu.Unlock()
			d.notify()
			if d.Update != nil {
				d.Update(func() {})
			}
		}()
	}
	return d.view
}

// Reload has the next Get read the defaults again, as another saved them;
// a read under way answers with the ones before.
func (d *Defaults) Reload() {
	d.mu.Lock()
	d.readAt = time.Time{}
	d.saves++
	d.mu.Unlock()
	d.notify()
	if d.Update != nil {
		d.Update(func() {})
	}
}

// Save shows dv patched with p at once and has the Daemon save p; failed
// hears why it did not, on the UI thread. The next Get reads them again.
func (d *Defaults) Save(dv defaults.View, p defaults.Patch, failed func(error)) {
	view := defaults.ApplyPatch(dv, p)
	d.mu.Lock()
	d.view = &view
	d.saves++
	d.saving++
	d.mu.Unlock()
	d.notify()
	go func() {
		cl, err := d.Controller.Client()
		if err == nil {
			var res struct {
				Defaults map[string]any `json:"defaults"`
			}
			err = cl.Call(d.ctx(), "daemon.update_session_defaults", p.Params(), &res)
			if err == nil {
				if legacyID := defaults.RewrittenModel(dv, p, res.Defaults); legacyID != "" {
					retry := p
					retry.AcknowledgeLegacyModelID = &legacyID
					// Ignore a retry failure (for example "Model is not legacy"
					// when an org policy rewrote the slot): the first save succeeded.
					_ = cl.Call(d.ctx(), "daemon.update_session_defaults", retry.Params(), nil)
				}
			}
		}
		d.mu.Lock()
		d.saving--
		d.readAt = time.Time{}
		d.mu.Unlock()
		d.notify()
		d.runUpdate(func() {
			if err != nil && failed != nil {
				failed(err)
			}
		})
	}()
}
