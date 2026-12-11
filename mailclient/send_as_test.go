package mailclient

import "testing"

type sendAsListerStub struct {
	*MockMailClient
	list []string
	err  error
}

func (s *sendAsListerStub) SendAsAddresses() ([]string, error) { return s.list, s.err }

// Both decorators pass the listing through, and SendAsListerFor finds the
// backend behind them -- while a backend that does not list its send-as
// addresses is not mistaken for one that does.
func TestSendAsListerPassesThroughDecorators(t *testing.T) {
	inner := &sendAsListerStub{MockMailClient: &MockMailClient{}, list: []string{"me@example.com", "alias@example.com"}}
	client := NewCheckingMailClient(NewReadOnlyMailClient(inner, "work"), "work", nil)

	lister, ok := SendAsListerFor(client)
	if !ok {
		t.Fatal("SendAsListerFor did not find the lister behind the decorators")
	}
	got, err := lister.SendAsAddresses()
	if err != nil || len(got) != 2 {
		t.Fatalf("list through decorators = %v, %v; want the inner list", got, err)
	}
	// The decorators themselves answer too, forwarding to the backend.
	if _, ok := any(client).(SendAsLister); !ok {
		t.Fatal("the checking decorator does not implement SendAsLister")
	} else if got, err := client.SendAsAddresses(); err != nil || len(got) != 2 {
		t.Fatalf("decorator SendAsAddresses = %v, %v", got, err)
	}

	plain := NewCheckingMailClient(&MockMailClient{}, "work", nil)
	if _, ok := SendAsListerFor(plain); ok {
		t.Error("a backend with no listing was mistaken for a lister behind the decorator")
	}
	if _, err := plain.SendAsAddresses(); err == nil {
		t.Error("the decorator over a non-lister did not report that it does not list")
	}
}

func TestSendAsListedExactAndWildcard(t *testing.T) {
	list := []string{"me@example.com", "*@example.org"}
	for _, tc := range []struct {
		addr string
		want bool
	}{
		{"me@example.com", true},
		{"ME@Example.com", true},
		{"anyone@example.org", true},
		{"anyone@elsewhere.example", false},
		{"me@example.org", true},
	} {
		if got := SendAsListed(list, tc.addr); got != tc.want {
			t.Errorf("SendAsListed(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}
