import http from 'k6/http';

// POPRAWNY scenariusz (open-loop): stała częstotliwość napływu (200 RPS)
// niezależna od spowolnienia serwera -> ujawnia prawdziwe kolejkowanie i p99!
export const options = {
  scenarios: {
    open_model: {
      executor: 'constant-arrival-rate',
      rate: 200,
      timeUnit: '1s',
      duration: '10s',
      preAllocatedVUs: 50,
      maxVUs: 200,
    },
  },
};

export default function () {
  http.get('http://127.0.0.1:18090/work');
}
