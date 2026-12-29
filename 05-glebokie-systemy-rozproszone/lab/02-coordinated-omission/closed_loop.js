import http from 'k6/http';

// BŁĘDNY scenariusz (closed-loop): stała liczba VU czeka na odpowiedź
// przed wysłaniem kolejnego żądania -> podczas pauzy serwera NIE wysyła ruchu!
export const options = {
  vus: 5,
  duration: '10s',
};

export default function () {
  http.get('http://127.0.0.1:18090/work');
}
